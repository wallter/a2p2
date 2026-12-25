package harness

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
)

const wakeCmd = "exec /opt/a2p2 hook --harness claude --event Wake"

func stopEntries(t *testing.T, p string) []json.RawMessage {
	t.Helper()
	var doc struct {
		Hooks map[string][]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(readString(t, p)), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Hooks["Stop"]
}

func TestInstallClaudeAddsTheWakeHookBesideForeignStopHooksAndUninstallTakesIt(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	p := hookPath("claude", o)
	writeHooks(t, p, oddHooks)
	if WakeInstalled("claude", o) {
		t.Fatal("the old Stop hook passed for the wake hook")
	}
	rep, err := Install("claude", o)
	if err != nil || !strings.Contains(rep, "UserPromptSubmit, Stop, SessionStart, StopFailure, PermissionRequest") || !WakeInstalled("claude", o) {
		t.Fatalf("%v\n%s", err, rep)
	}
	stop := stopEntries(t, p)
	if len(stop) != 3 || !strings.Contains(string(stop[0]), "my-wrapper") || !strings.Contains(string(stop[1]), "notify-send done") {
		t.Fatalf("foreign Stop hooks: %s", stop)
	}
	var e struct{ Hooks []map[string]any }
	if err := json.Unmarshal(stop[2], &e); err != nil || len(e.Hooks) != 1 || e.Hooks[0]["command"] != wakeCmd ||
		e.Hooks[0]["asyncRewake"] != true || e.Hooks[0]["timeout"] != float64(604800) {
		t.Fatalf("wake hook: %s %v", stop[2], err)
	}
	first := readString(t, p)
	if rep, err = Install("claude", o); err != nil || !strings.Contains(rep, "already up to date") || readString(t, p) != first {
		t.Fatalf("a second install changed the file: %v\n%s", err, rep)
	}
	if _, err := Uninstall("claude", o); err != nil || WakeInstalled("claude", o) || strings.Contains(readString(t, p), "asyncRewake") {
		t.Fatalf("uninstall left the wake hook: %v\n%s", err, readString(t, p))
	}
}

func TestInstallLeavesAStopValueThatIsNoArrayAndSaysMailDoesNotWake(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	p := hookPath("claude", o)
	writeHooks(t, p, `{"hooks":{"Stop":"mine"}}`)
	rep, err := Install("claude", o)
	if err != nil || !strings.Contains(rep, "does not wake") || !strings.Contains(readString(t, p), `"Stop":"mine"`) {
		t.Fatalf("%v\n%s\n%s", err, rep, readString(t, p))
	}
}

func TestInstallRepairsAWakeHookThatCouldNotWake(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	p := hookPath("claude", o)
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	good := readString(t, p)
	for old, broken := range map[string]string{`"asyncRewake": true`: `"asyncRewake": false`, `"timeout": 604800`: `"timeout": 5`} {
		before, stop, _ := strings.Cut(good, `"Stop":`)
		writeHooks(t, p, before+`"Stop":`+strings.Replace(stop, old, broken, 1))
		if readString(t, p) == good || len(missingWake("claude", o)) != 1 {
			t.Fatalf("%s passed for a wake hook:\n%s", broken, readString(t, p))
		}
		if _, err := Install("claude", o); err != nil || len(missingWake("claude", o)) != 0 || len(stopEntries(t, p)) != 1 {
			t.Fatalf("not repaired: %v\n%s", err, readString(t, p))
		}
	}
}

func TestDoctorSaysWhetherTheWakeHookIsThere(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	look := func() Check {
		for _, c := range Doctor(o) {
			if c.Name == "claude hook" {
				return c
			}
		}
		t.Fatal("no claude hook line")
		return Check{}
	}
	if c := look(); !c.OK || !strings.Contains(c.Info, "wakes an idle session") {
		t.Fatalf("installed: %+v", c)
	}
	p := hookPath("claude", o)
	writeHooks(t, p, strings.ReplaceAll(readString(t, p), "--event Wake", "--event Stop"))
	if c := look(); c.OK || !strings.Contains(c.Info, "missing") || c.Fix != "a2p2 install claude" {
		t.Fatalf("missing: %+v", c)
	}
}

func TestTheWakeHookWaitsOnlyInAnInteractiveSessionOfAnAgentThatUsesA2P2(t *testing.T) {
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	c, send, _ := hookEnv(t)
	ask := func(entry, mode string, set daemon.Wake) string {
		t.Helper()
		t.Setenv("CLAUDE_CODE_ENTRYPOINT", entry)
		var out bytes.Buffer
		in := `{"cwd":"/work/proj","permission_mode":"` + mode + `","stop_hook_active":true,"hook_event_name":"Stop"}`
		if err := HookWith(t.Context(), c, "claude", WakeEvent, "", set, strings.NewReader(in), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	send()
	if got := ask("cli", "default", ""); got != "" {
		t.Fatalf("an agent that only registered: %q", got)
	}
	agent := "claude-proj@" + hookNode[:8]
	if err := c.Call(t.Context(), "identity", localapi.IdentityReq{Agent: agent}, nil); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		entry, mode string
		set         daemon.Wake
		want        bool
	}{
		{"cli", "default", "", true}, {"cli", "bypassPermissions", "", true}, {"cli", "default", daemon.WakeOff, false},
		{"cli", "bypassPermissions", daemon.WakeOff, false}, {"sdk-cli", "bypassPermissions", "", false}, {"", "default", "", false},
	} {
		if got := ask(x.entry, x.mode, x.set); (got == agent) != x.want || got != "" && got != agent {
			t.Errorf("%+v: %q", x, got)
		}
	}
}

// The prompt that Claude Code 2.1.358 gave the hook in the turn that a wake
// started (captured 2026-12-24).
func TestTheTurnOfAWakeGetsNoNoticeAndDoesNotStartAfterThePersonStoppedOne(t *testing.T) {
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	c, send, _ := hookEnv(t)
	send()
	const woke = `<task-notification>\n<summary>Stop hook feedback</summary>\n</task-notification>\n<system-reminder>\nStop hook blocking error from command \"SessionStart:startup\": ` + WakePrompt + `\n\n</system-reminder>`
	const stopped = `{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user for tool use]"}]}}` + "\n" + `{"type":"mode"}` + "\n"
	path := filepath.Join(t.TempDir(), "t.jsonl")
	for name, x := range map[string]struct {
		transcript string
		refused    bool
		wake       daemon.Wake
	}{
		"stopped": {stopped, true, ""}, "stopped after much text": {`{"type":"assistant","message":{"content":"` + strings.Repeat("x", 100<<10) + `"}}` + "\n" + stopped, true, ""},
		"typed since": {stopped + `{"type":"user","message":{"content":"go on"}}` + "\n" + `{"type":"assistant","message":{"content":"ok"}}` + "\n", false, ""},
		"no file":     {"", false, ""}, "turned off since": {"", true, daemon.WakeOff},
	} {
		_ = os.Remove(path)
		if x.transcript != "" {
			writeHooks(t, path, x.transcript)
		}
		var out bytes.Buffer
		in := `{"cwd":"/work/proj","permission_mode":"bypassPermissions","transcript_path":"` + path + `","prompt":"` + woke + `"}`
		if err := HookWith(t.Context(), c, "claude", "UserPromptSubmit", "", x.wake, strings.NewReader(in), &out); err != nil {
			t.Fatal(err)
		}
		var got struct{ Decision, Reason string }
		if out.Len() > 0 && json.Unmarshal(out.Bytes(), &got) != nil {
			t.Errorf("%s: %s", name, out.String())
		}
		if (got.Decision == "block") != x.refused || (out.Len() > 0) != x.refused {
			t.Errorf("%s: %q", name, out.String())
		}
	}
}

func TestOnlyOffAndAnUnwatchedSessionStopAWake(t *testing.T) {
	for entry, watched := range map[string]bool{"cli": true, "sdk-cli": false, "": false} {
		t.Setenv("CLAUDE_CODE_ENTRYPOINT", entry)
		for _, name := range Names {
			if Wakes(name, "") != (name != "claude" || watched) || Wakes(name, daemon.WakeOff) {
				t.Errorf("%s, entrypoint %q", name, entry)
			}
		}
	}
}
