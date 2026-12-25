package sessions

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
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
			return head + marked("- ", in.Old) + marked("+ ", in.New), true
		}
	case "Write":
		var in struct {
			Path    string `json:"file_path,case:strict"`
			Content string `json:"content,case:strict"`
		}
		if exactly(input, &in) && in.Path != "" {
			if in.Content == "" {
				return oneLine(in.Path) + "\n(the whole file will be empty)", true
			}
			return oneLine(in.Path) + "\n(the whole file will be:)" + marked("+ ", in.Content), true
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
	return "\n" + mark + strings.ReplaceAll(text, "\n", "\n"+mark)
}

func oneLine(path string) string {
	if strings.ContainsFunc(path, unicode.IsControl) {
		return strconv.Quote(path)
	}
	return path
}
