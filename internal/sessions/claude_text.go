package sessions

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// claudeText writes out what a tool of Claude Code is about to do. whole says that
// this is all of it and that a person can judge it: true for a command, a change
// of a file, and the tools whose input says everything. A field that is not known
// here makes any of them not whole.
func claudeText(tool string, input json.RawMessage) (text string, whole bool) {
	switch tool {
	case "Bash":
		var in struct {
			Command     string  `json:"command,case:strict"`
			Description string  `json:"description,case:strict"` // the agent's own words: not shown
			Timeout     float64 `json:"timeout,case:strict"`     // changes nothing that is done
			Background  bool    `json:"run_in_background,case:strict"`
			NoSandbox   bool    `json:"dangerouslyDisableSandbox,case:strict"`
		}
		if exactly(input, &in) && in.Command != "" {
			var notes []string
			if in.NoSandbox {
				notes = append(notes, "WITHOUT the sandbox")
			}
			if in.Background {
				notes = append(notes, "in the background")
			}
			if len(notes) > 0 {
				return "# " + strings.Join(notes, ", ") + "\n" + in.Command, true
			}
			return in.Command, true
		}
	case "Edit":
		var in struct {
			Path string `json:"file_path,case:strict"`
			Old  string `json:"old_string,case:strict"`
			New  string `json:"new_string,case:strict"`
			All  bool   `json:"replace_all,case:strict"`
		}
		if exactly(input, &in) && in.Path != "" {
			head := oneLine(in.Path)
			if in.All {
				head += "\n(every place where this text is)"
			}
			return head + "\n" + marked("- ", in.Old) + marked("+ ", in.New), true
		}
	case "Write":
		var in struct {
			Path    string `json:"file_path,case:strict"`
			Content string `json:"content,case:strict"`
		}
		if exactly(input, &in) && in.Path != "" {
			if in.Content == "" {
				return oneLine(in.Path) + "\n(the whole file will be empty)\n", true
			}
			return oneLine(in.Path) + "\n(the whole file will be:)\n" + marked("+ ", in.Content), true
		}
	}
	var b bytes.Buffer
	if json.Indent(&b, input, "", "  ") != nil {
		return "", false
	}
	says := []string{"Read", "Glob", "Grep", "WebFetch", "WebSearch", "NotebookEdit"}
	return b.String(), strings.HasPrefix(tool, "mcp__") || slices.Contains(says, tool)
}

// exactly decodes an object that has no other fields than into.
func exactly(input json.RawMessage, into any) bool {
	d := json.NewDecoder(bytes.NewReader(input))
	d.DisallowUnknownFields()
	return d.Decode(into) == nil
}

// marked puts a mark before each line, so that no text can look like another part.
func marked(mark, text string) string {
	if text == "" {
		return ""
	}
	return mark + strings.ReplaceAll(text, "\n", "\n"+mark) + "\n"
}

func oneLine(path string) string {
	if strings.ContainsFunc(path, unicode.IsControl) {
		return strconv.Quote(path)
	}
	return path
}

const transcriptTail = 256 << 10

// settled reports whether the transcript of the session has the result of the call
// that a asks about, which began at since. It tells apart several prompts that are
// open at once in one session; a call that runs for long has no result yet. The
// format is not documented (seen in 2.1.358): what cannot be read settles nothing.
func settled(a ClaudeAsk, since time.Time) bool {
	var input map[string]any
	if json.Unmarshal(a.Input, &input) != nil {
		return false
	}
	calls := map[string]bool{}
	for line := range bytes.SplitSeq(tailOf(a.Transcript), []byte("\n")) {
		var e struct {
			Timestamp time.Time
			Message   struct{ Content json.RawMessage }
		}
		var parts []struct {
			Type, ID, Name string
			Input          map[string]any
			ToolUseID      string `json:"tool_use_id"`
		}
		if json.Unmarshal(line, &e) != nil || json.Unmarshal(e.Message.Content, &parts) != nil {
			continue
		}
		for _, p := range parts {
			switch {
			case p.Type == "tool_use" && p.Name == a.Tool && within(p.Input, input):
				calls[p.ID] = true
			case p.Type == "tool_result" && calls[p.ToolUseID] && e.Timestamp.After(since):
				return true
			}
		}
	}
	return false
}

// within: the hook gets the input with the default values filled in.
func within(part, all map[string]any) bool {
	for k, v := range part {
		if !reflect.DeepEqual(v, all[k]) {
			return false
		}
	}
	return true
}

func tailOf(path string) []byte {
	if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if size, err := f.Seek(0, io.SeekEnd); err == nil {
		_, _ = f.Seek(max(0, size-transcriptTail), io.SeekStart)
	}
	b, _ := io.ReadAll(io.LimitReader(f, transcriptTail))
	return b
}
