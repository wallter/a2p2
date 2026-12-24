package harness

import (
	"os"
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

func gone(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s is still there (%v)", p, err)
		}
	}
}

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
