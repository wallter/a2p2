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

// claudeCalls are the calls of the transcript that a prompt can be about: with its
// tool and input, and without a result when it was asked. The hook is not told
// which call it is for, and equal ones can wait at the same time (both seen in
// 2.1.358), so only what holds for all of them is known of the prompt. The format is
// not documented: what cannot be read says nothing.
type claudeCalls struct {
	open  int // without a result; one that runs has none either
	hook  int // whose result says that a hook answered
	there int // whose result says that the person in the session did
	other int // with a result that does not say
}

// ended reports that none of them can wait for an answer any more.
func (c claudeCalls) ended() bool { return c.open == 0 && c.hook+c.there+c.other > 0 }

func callsOf(a ClaudeAsk, since time.Time) (c claudeCalls) {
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
				switch by := e.PermissionDecision.Source; {
				case !e.Timestamp.After(since):
				case by == "hook":
					c.hook++
				case by != "" || e.ToolDenialByPerson:
					c.there++
				default:
					c.other++
				}
			}
		}
	}
	c.open = len(open)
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
