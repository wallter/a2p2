package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const agyCmd = "/opt/a2p2 hook --harness agy --event "

const agyFresh = `{
  "a2p2": {
    "PreInvocation": [
      {
        "command": "/opt/a2p2 hook --harness agy --event PreInvocation",
        "timeout": 5,
        "type": "command"
      }
    ]
  }
}
`

const agyMine = `{
  "mine": {
    "Stop": [
      {"type": "command", "command": "say done"}
    ]
  }
}
`

func agyHookCheck(t *testing.T, o Options) Check {
	t.Helper()
	for _, c := range Doctor(o) {
		if c.Name == "agy hook" {
			return c
		}
	}
	t.Fatal("no agy hook check")
	return Check{}
}

func TestAgyInstallWritesANamedHook(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	p := hookPath("agy", o)
	for range 2 {
		if _, err := Install("agy", o); err != nil {
			t.Fatal(err)
		}
		if got := readString(t, p); got != agyFresh {
			t.Fatalf("got:\n%s", got)
		}
	}
	if c := agyHookCheck(t, o); !c.OK {
		t.Fatalf("doctor: %+v", c)
	}
	if _, err := Uninstall("agy", o); err != nil {
		t.Fatal(err)
	}
	gone(t, p, p+newSuffix, p+bakSuffix)
}

func TestAgyInstallLeavesForeignFlatEntriesAndSaysAgyRejectsTheFile(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	p := hookPath("agy", o)
	const mine = `{"type":"command","command":"mine"}`
	writeHooks(t, p, `{"PreInvocation":[`+mine+`],"a2p2":{"PostInvocation":[`+mine+`]}}`)
	rep, err := Install("agy", o)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rep, "agy rejects") || !strings.Contains(rep, "PreInvocation") {
		t.Errorf("report: %s", rep)
	}
	want := `{"PreInvocation":[` + mine + `],"a2p2":{"PostInvocation":[` + mine +
		`],"PreInvocation":[{"command":"` + agyCmd + `PreInvocation","timeout":5,"type":"command"}]}}`
	if got := readString(t, p); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	c := agyHookCheck(t, o)
	if c.OK || !strings.Contains(c.Info, "agy rejects") || !strings.Contains(c.Fix, "under a hook name") {
		t.Errorf("doctor: %+v", c)
	}
	if _, err := Uninstall("agy", o); err != nil {
		t.Fatal(err)
	}
	if got, want := readString(t, p), `{"PreInvocation":[`+mine+`],"a2p2":{"PostInvocation":[`+mine+`]}}`; got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestAgyUninstallTakesItsEntryFromEveryNamedHook(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	if _, err := Install("agy", o); err != nil {
		t.Fatal(err)
	}
	p := hookPath("agy", o)
	const ours = `{"type":"command","command":"/opt/a2p2 hook --harness agy --event PreInvocation"}`
	writeHooks(t, p, `{"a2p2":{"enabled":false,"PreInvocation":[`+ours+`]},"mine":{"PreInvocation":[`+ours+`]},"empty":{}}`)
	if _, err := Uninstall("agy", o); err != nil {
		t.Fatal(err)
	}
	// The person's switch stays; so does a hook that never held anything of ours.
	want := map[string]any{"a2p2": map[string]any{"enabled": false}, "empty": map[string]any{}}
	if got := readJSON(t, p); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestAgyInstallKeepsAHookThePersonDisabled(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	p := hookPath("agy", o)
	writeHooks(t, p, `{"a2p2":{"enabled":false,"PreInvocation":[{"type":"command","command":"/old/a2p2 hook --harness agy --event PreInvocation"}]}}`)
	if _, err := Install("agy", o); err != nil {
		t.Fatal(err)
	}
	if got := readString(t, p); !strings.Contains(got, `"enabled":false`) || strings.Contains(got, "/old/a2p2") || !strings.Contains(got, agyCmd) {
		t.Fatalf("got %s", got)
	}
	if c := agyHookCheck(t, o); c.OK || !strings.Contains(c.Info, "disabled") {
		t.Errorf("doctor: %+v", c)
	}
}

func TestAgyUninstallKeepsASwitchThePersonHadSetBefore(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	p := hookPath("agy", o)
	const before = `{"a2p2":{"enabled":false}}`
	writeHooks(t, p, before)
	if _, err := Install("agy", o); err != nil {
		t.Fatal(err)
	}
	if _, err := Uninstall("agy", o); err != nil {
		t.Fatal(err)
	}
	if got := readString(t, p); got != before {
		t.Fatalf("got %s", got)
	}
	gone(t, p+bakSuffix)
}

func TestAgyInstallRefusesAHookNamedA2P2ThatIsNoObject(t *testing.T) {
	t.Parallel()
	for _, body := range []string{`{"a2p2":"x"}`, `{"a2p2":{"PreInvocation":{}}}`} {
		o, r := setup(t)
		p := hookPath("agy", o)
		writeHooks(t, p, body)
		if _, err := Install("agy", o); err == nil || !strings.Contains(err.Error(), "will not touch it") {
			t.Errorf("%s: %v", body, err)
		}
		// Refused before the MCP registration or the install record change.
		if len(r.calls) != 0 {
			t.Errorf("%s: ran %q", body, r.calls)
		}
		gone(t, o.StateDir)
		if got := readString(t, p); got != body {
			t.Errorf("changed: %s", got)
		}
	}
}

func TestAgyDoctorSaysThatMailDoesNotWakeIt(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	c := wakeCheck("agy", o)
	if c.OK || c.Status != StatusNo || !strings.Contains(c.Info, "does not wake an idle session by itself") || !strings.Contains(c.Fix, "when mail comes") {
		t.Errorf("%+v", c)
	}
}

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
