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
	if err != nil || !strings.Contains(rep, "UserPromptSubmit, Stop, SessionStart, StopFailure") || !WakeInstalled("claude", o) {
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

func TestInstallLeavesAgyWithoutAWakeHook(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"agy"} {
		o, _ := setup(t)
		if _, err := Install(name, o); err != nil {
			t.Fatal(err)
		}
		if got := readString(t, hookPath(name, o)); strings.Contains(got, WakeEvent) {
			t.Errorf("%s: %s", name, got)
		}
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
		writeHooks(t, p, strings.Replace(good, old, broken, 1))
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
	const manual, skips = "default", "bypassPermissions"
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
	if got := ask("cli", manual, ""); got != "" {
		t.Fatalf("an agent that only registered: %q", got)
	}
	agent := "claude-web@" + hookNode[:8]
	if err := c.Call(t.Context(), "identity", localapi.IdentityReq{Agent: agent}, nil); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		entry, mode string
		set         daemon.Wake
		want        bool
	}{
		{"cli", manual, "", true}, {"cli", manual, daemon.WakeOff, false}, {"cli", manual, daemon.WakeAlways, true},
		{"cli", skips, "", false}, {"cli", skips, daemon.WakeOff, false}, {"cli", skips, daemon.WakeAlways, true},
		{"sdk-cli", manual, "", false}, {"sdk-cli", manual, daemon.WakeAlways, false}, {"", manual, "", false},
	} {
		if got := ask(x.entry, x.mode, x.set); (got == agent) != x.want || got != "" && got != agent {
			t.Errorf("%+v: %q", x, got)
		}
	}
}

// The prompt that Claude Code 2.1.358 gave the hook in the turn that a wake
// started (captured 2026-12-24). SessionStart and StopFailure hooks know no mode.
func TestTheTurnOfAWakeGetsNoNoticeAndDoesNotStartWhereMailMustNotWake(t *testing.T) {
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	c, send, _ := hookEnv(t)
	send()
	const woke = `<task-notification>\n<summary>Stop hook feedback</summary>\n</task-notification>\n<system-reminder>\nStop hook blocking error from command \"SessionStart:startup\": ` + WakePrompt + `\n\n</system-reminder>`
	for _, x := range []struct {
		mode    string
		set     daemon.Wake
		refused bool
	}{{"default", "", false}, {"auto", "", false}, {"bypassPermissions", "", true}, {"bypassPermissions", daemon.WakeAlways, false}, {"default", daemon.WakeOff, true}} {
		var out bytes.Buffer
		in := `{"cwd":"/work/proj","permission_mode":"` + x.mode + `","prompt":"` + woke + `"}`
		if err := HookWith(t.Context(), c, "claude", "UserPromptSubmit", "", x.set, strings.NewReader(in), &out); err != nil {
			t.Fatal(err)
		}
		var got struct{ Decision, Reason string }
		if out.Len() > 0 && json.Unmarshal(out.Bytes(), &got) != nil {
			t.Errorf("%+v: %s", x, out.String())
		}
		if (got.Decision == "block") != x.refused || (out.Len() > 0) != x.refused {
			t.Errorf("%+v: %q", x, out.String())
		}
	}
}

func TestAWakeAfterThePersonStoppedTheTurnStartsNoneUntilThePersonTypes(t *testing.T) {
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	const stopped = `{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user for tool use]"}]}}` + "\n" + `{"type":"mode"}` + "\n"
	path := filepath.Join(t.TempDir(), "t.jsonl")
	for name, x := range map[string]struct {
		transcript string
		refused    bool
	}{
		"stopped": {stopped, true}, "stopped after much text": {`{"type":"assistant","message":{"content":"` + strings.Repeat("x", 100<<10) + `"}}` + "\n" + stopped, true},
		"typed since": {stopped + `{"type":"user","message":{"content":"go on"}}` + "\n" + `{"type":"assistant","message":{"content":"ok"}}` + "\n", false},
		"no file":     {"", false},
	} {
		_ = os.Remove(path)
		if x.transcript != "" {
			writeHooks(t, path, x.transcript)
		}
		if why := refuseWake(&hookInput{Mode: "default", Transcript: path}, ""); (why != "") != x.refused {
			t.Errorf("%s: %q", name, why)
		}
	}
}

func TestOnlyAlwaysWakesASessionThatAsksForNoPermission(t *testing.T) {
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	for _, x := range []struct {
		name, mode string
		asks       bool
	}{
		{"claude", "auto", true}, {"claude", "bypassPermissions", false}, {"codex", "default", true}, {"codex", "bypassPermissions", false},
		{"hermes", "", true}, {"hermes", "bypassPermissions", false}, {"opencode", "", false}, {"pi", "", false},
	} {
		if Wakes(x.name, "", x.mode) != x.asks || !Wakes(x.name, daemon.WakeAlways, x.mode) || Wakes(x.name, daemon.WakeOff, x.mode) {
			t.Errorf("%+v", x)
		}
		if note := SettingNote(x.name, "", x.mode); (note == "") != x.asks || SettingNote(x.name, daemon.WakeAlways, x.mode) != "" || SettingNote(x.name, daemon.WakeOff, x.mode) == "" {
			t.Errorf("%+v: %q", x, note)
		}
	}
}

func TestTheNoticeAsksForNoWaitWhereTheWakeHookListens(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	c, send, _ := hookEnv(t)
	send()
	installed := false
	asks := func(mode string, set daemon.Wake) bool {
		t.Helper()
		var out bytes.Buffer
		in := `{"cwd":"/work/proj","permission_mode":"` + mode + `"}`
		if err := HookWith(t.Context(), c, "claude", "UserPromptSubmit", "", set, strings.NewReader(in), &out); err != nil || !strings.Contains(out.String(), "unread") {
			t.Fatalf("%v %q", err, out.String())
		}
		if named := strings.Contains(out.String(), "Mail does not wake this session"); installed && named != (mode == bypass || set == daemon.WakeOff) {
			t.Errorf("%s %q: %s", mode, set, out.String())
		}
		return strings.Contains(out.String(), "a2p2 wait")
	}
	if !asks("default", "") {
		t.Error("not installed: the notice names no wait")
	}
	p := hookPath("claude", Options{HomeDir: home})
	bin := filepath.Join(home, "a2p2")
	writeHooks(t, p, `{"hooks":{"Stop":[{"hooks":[{"type":"command","asyncRewake":true,"timeout":604800,"command":"`+strings.Replace(wakeCmd, "/opt/a2p2", bin, 1)+`"}]}]}}`)
	if !asks("default", "") {
		t.Error("the hook's program is missing and the notice names no wait")
	}
	if err := os.WriteFile(bin, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	installed = true
	if asks("default", "") {
		t.Error("the notice asks for a second wait")
	}
	if !asks("bypassPermissions", "") || !asks("default", daemon.WakeOff) {
		t.Error("the hook does not wait here and the notice names no wait")
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
}
