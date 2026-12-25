package sessions

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"time"
)

const transcriptTail = 256 << 10

// claudeCall is what the transcript of a session says of the call that a prompt is
// about. It tells apart several prompts that are open at once in one session, and
// whose answer counted. The format is not documented (seen in 2.1.358): what cannot
// be read says nothing.
type claudeCall struct {
	waits bool // it is there, and has no result yet; one that runs has none either
	ended bool // it has a result, later than the prompt
	other bool // and the result names another answer than the one of a hook
}

func callOf(a ClaudeAsk, since time.Time) (c claudeCall) {
	var input map[string]any
	if json.Unmarshal(a.Input, &input) != nil {
		return c
	}
	open := map[string]bool{}
	for line := range bytes.SplitSeq(tailOf(a.Transcript), []byte("\n")) {
		var e struct {
			Timestamp          time.Time
			Message            struct{ Content json.RawMessage }
			PermissionDecision struct{ Source string }
			ToolDenialByPerson bool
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
				open[p.ID] = true
			case p.Type == "tool_result" && open[p.ToolUseID]:
				delete(open, p.ToolUseID)
				if e.Timestamp.After(since) {
					by := e.PermissionDecision.Source
					c.ended, c.other = true, e.ToolDenialByPerson || by != "" && by != "hook"
				}
			}
		}
	}
	c.waits = len(open) > 0
	return c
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
