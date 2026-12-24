package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// These tests share hookEnv, which sets a package variable: not parallel.

func TestAgyHookSpeaksOnlyAtTheStartOfATurn(t *testing.T) {
	c, send, _ := hookEnv(t)
	send()
	for fields, speaks := range map[string]bool{
		`"invocationNum":0,"initialNumSteps":4`: true,
		`"invocationNum":"0"`:                   true,
		// protojson leaves out a zero unless told otherwise.
		`"initialNumSteps":4`:                  true,
		`"invocationNum":null`:                 true,
		`"invocationNum":1`:                    false,
		`"invocationNum":2`:                    false,
		`"invocationNum":"1"`:                  false,
		`"invocationNum":-1`:                   false,
		`"invocationNum":{}`:                   false,
		`"invocationNum":false`:                false,
		`"invocationNum":0,"surprise":{"a":1}`: true,
	} {
		var out bytes.Buffer
		in := `{"conversationId":` + string(mustJSON(t, fields)) + `,"workspacePaths":["/work/proj"],"lastUserInput":"fix the test",` + fields + `}`
		if err := Hook(context.Background(), c, "agy", "PreInvocation", strings.NewReader(in), &out); err != nil {
			t.Fatal(err)
		}
		if !speaks {
			if out.Len() != 0 {
				t.Errorf("%s: printed %q", fields, out.String())
			}
			continue
		}
		var v struct {
			Steps []struct {
				Message struct {
					Text string `json:"systemMessage"`
				} `json:"systemMessage"`
			} `json:"injectSteps"`
		}
		if err := json.Unmarshal(out.Bytes(), &v); err != nil || len(v.Steps) != 1 {
			t.Errorf("%s: %v: %q", fields, err, out.String())
			continue
		}
		text, _ := json.Marshal(v.Steps[0].Message.Text)
		want := `{"injectSteps":[{"systemMessage":{"systemMessage":` + string(text) + `}}]}` + "\n"
		if out.String() != want || !strings.HasPrefix(v.Steps[0].Message.Text, "[a2p2] 1 unread in room local for agy-proj: ") {
			t.Errorf("%s: got %q", fields, out.String())
		}
	}
}

func TestAgyHookStaysSilentOnInputItCannotUse(t *testing.T) {
	t.Setenv("A2P2_NAME", "")
	c, send, _ := hookEnv(t)
	send()
	for _, in := range []string{
		"", "{", "[]", "null", "42", `"text"`, "{}",
		`{"invocationNum":0}`,
		`{"invocationNum":0,"workspacePaths":"/work/proj"}`,
		`{"invocationNum":0,"workspacePaths":[7],"cwd":7}`,
		`{"invocationNum":0,"cwd":"/unknown"}`,
		`{"INVOCATIONNUM":0,"WorkspacePaths":["/work/proj"]}`,
		`{"workspacePaths":["/work/proj"],"lastUserInput":` + string(mustJSON(t, WakePrompt+"\n")) + `}`,
	} {
		var out bytes.Buffer
		if err := Hook(context.Background(), c, "agy", "PreInvocation", strings.NewReader(in), &out); err != nil || out.Len() != 0 {
			t.Errorf("%q: %v %q", in, err, out.String())
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
