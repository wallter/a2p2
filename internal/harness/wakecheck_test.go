package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
)

func wakeLine(t *testing.T, name string, o Options) Check {
	t.Helper()
	for _, c := range Doctor(o) {
		if c.Name == name+" wakes when idle" {
			return c
		}
	}
	t.Fatalf("no wake line for %s: %+v", name, Doctor(o))
	return Check{}
}

func TestDoctorSaysWhetherAnIdleClaudeSessionCanBeWoken(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	o.Dir = t.TempDir()
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	user, project := hookPath("claude", o), filepath.Join(o.Dir, ".claude", "settings.json")
	good := readString(t, user)
	other := filepath.Join(t.TempDir(), "a2p2")
	if err := os.WriteFile(other, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	reset := func() { writeHooks(t, user, good); os.Remove(project) }
	for _, x := range []struct {
		name       string
		wake       daemon.Wake
		set        func()
		ok         bool
		status     string
		info, fix  string
		hookListed bool // WakeInstalled, which knows no config key
	}{
		{"installed", "", func() {}, true, "", "skips permission prompts (doctor cannot see that)", "", true},
		{"always", daemon.WakeAlways, func() {}, true, "", "yes, once the agent has used a2p2", "", true},
		{"a shared folder", "", func() {}, true, "", "in a folder that several agents use, only a session started with A2P2_NAME", "", true},
		{"off", daemon.WakeOff, func() {}, false, StatusNo, `"off" in config.json`, "remove", true},
		{"all hooks off", "", func() { writeHooks(t, user, strings.Replace(good, "{", `{"disableAllHooks":true,`, 1)) }, false, StatusNo, `"disableAllHooks" is on in ` + user, "remove", false},
		{"all hooks off in the project", "", func() { writeHooks(t, project, `{"disableAllHooks":true}`) }, false, StatusNo, project, "remove", false},
		{"the project turns hooks on again", "", func() {
			writeHooks(t, user, strings.Replace(good, "{", `{"disableAllHooks":true,`, 1))
			writeHooks(t, project, `{"disableAllHooks":false}`)
		}, true, "", "yes", "", true},
		{"missing program", "", func() { writeHooks(t, user, strings.ReplaceAll(good, o.Binary, "/gone/a2p2")) }, false, "", "/gone/a2p2, which is not there", "a2p2 install claude", false},
		{"another program", "", func() { writeHooks(t, user, strings.ReplaceAll(good, o.Binary, other)) }, false, "", "runs another a2p2: " + other, "a2p2 install claude", true},
		{"the hook that wakes is broken, a plain one beside it is not", "", func() {
			var doc map[string]any
			_ = json.Unmarshal([]byte(good), &doc)
			stop := doc["hooks"].(map[string]any)["Stop"].([]any)[0].(map[string]any)
			hook := stop["hooks"].([]any)[0].(map[string]any)
			plain := map[string]any{"type": "command", "command": hook["command"], "timeout": 5}
			hook["command"] = strings.ReplaceAll(hook["command"].(string), o.Binary, "/gone/a2p2")
			stop["hooks"] = []any{hook, plain}
			b, _ := json.Marshal(doc)
			writeHooks(t, user, string(b))
		}, false, "", "/gone/a2p2, which is not there", "a2p2 install claude", false},
		{"no hook", "", func() { writeHooks(t, user, `{}`) }, false, StatusNo, "no settings file", "a2p2 install claude", false},
		{"only in the project", "", func() { writeHooks(t, user, `{}`); writeHooks(t, project, good) }, true, "", "by the hook in " + project, "", true},
	} {
		reset()
		x.set()
		o.Wake = x.wake
		c := wakeLine(t, "claude", o)
		if c.OK != x.ok || c.Status != x.status || !strings.Contains(c.Info, x.info) || !strings.Contains(c.Fix, x.fix) || (c.Fix == "") != (x.fix == "") {
			t.Errorf("%s: %+v", x.name, c)
		}
		if x.wake == daemon.WakeAlways && strings.Contains(c.Info, "skips") {
			t.Errorf("%s: %+v", x.name, c)
		}
		if got := WakeInstalled(o); got != x.hookListed {
			t.Errorf("%s: WakeInstalled = %v", x.name, got)
		}
	}
}

func TestDoctorTakesTheHooksOfTheProjectsOwnSettings(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"settings.json", "settings.local.json"} {
		o, _ := setup(t)
		o.Run = fakeCLI(o.HomeDir)
		if _, err := Install("claude", o); err != nil {
			t.Fatal(err)
		}
		user := hookPath("claude", o)
		o.Dir = t.TempDir()
		writeHooks(t, filepath.Join(o.Dir, ".claude", file), readString(t, user))
		if err := os.Remove(user); err != nil {
			t.Fatal(err)
		}
		for _, c := range Doctor(o) {
			if strings.HasPrefix(c.Name, "claude") && !c.OK {
				t.Errorf("%s: %+v", file, c)
			}
		}
		if _, err := os.Stat(user); err == nil {
			t.Error("doctor wrote the user's settings")
		}
	}
}

func TestDoctorSaysHowEachOtherHarnessCanBeWoken(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	for name, want := range map[string]string{"codex": "a person runs", "agy": "a2p2 wait in the background", "opencode": "calls inbox between steps", "hermes": "notify_on_complete"} {
		if _, err := Install(name, o); err != nil {
			t.Fatal(name, err)
		}
		if c := wakeLine(t, name, o); c.OK || c.Status != StatusNo || !strings.HasPrefix(c.Info, "no") || !strings.Contains(c.Info, want) || c.Fix == "" && name != "opencode" {
			t.Errorf("%s: %+v", name, c)
		}
	}
	if c := wakeLine(t, "codex", o); !strings.Contains(c.Fix, codexRecipe) {
		t.Errorf("%+v", c)
	}
	if b, err := os.ReadFile("../../docs/HARNESSES.md"); err != nil || !strings.Contains(string(b), "\n## Codex wake\n") {
		t.Error("the section the texts name is gone:", err)
	}
}

func TestAnInstallFollowsClaudesConfigFolder(t *testing.T) {
	home, second := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_PROJECT_DIR", t.TempDir())
	o, _ := setup(t)
	o.HomeDir = ""
	run := func(dir string) {
		t.Setenv(claudeConfigDir, dir)
		if dir == "" {
			dir = home
		}
		o.Run = fakeCLI(dir) // as Claude Code does, it keeps .claude.json there
	}
	hooks := func(p string) bool { b, _ := os.ReadFile(p); return strings.Contains(string(b), "--event Wake") }
	first, other := filepath.Join(home, ".claude", "settings.json"), filepath.Join(second, "settings.json")
	run("")
	if _, err := Install("claude", o); err != nil || !hooks(first) {
		t.Fatal(err)
	}
	run(second)
	if WakeInstalled(o) {
		t.Fatal("the first account's hook passed for the second's")
	}
	if _, err := Install("claude", o); err != nil || !hooks(other) || !WakeInstalled(o) {
		t.Fatal(err, "no hooks in "+other)
	}
	for _, c := range Doctor(o) {
		if strings.HasPrefix(c.Name, "claude") && !c.OK {
			t.Errorf("%+v", c)
		}
	}
	if rep, err := Uninstall("claude", o); err != nil || hooks(other) || !hooks(first) {
		t.Fatalf("%v\n%s", err, rep)
	}
	run("")
	if rep, err := Uninstall("claude", o); err != nil || hooks(first) {
		t.Fatalf("the first install lost its record: %v\n%s", err, rep)
	}
}

func TestARelativeConfigFolderIsAnInstallOfItsOwnInEachDirectory(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_PROJECT_DIR", t.TempDir())
	t.Setenv(claudeConfigDir, ".profile")
	o, _ := setup(t)
	o.HomeDir = ""
	mcp := func(dir string) string { return filepath.Join(dir, ".profile", ".claude.json") }
	in := func(dir string) {
		t.Chdir(dir)
		o.Run = fakeCLI(filepath.Join(dir, ".profile"))
	}
	first, second := t.TempDir(), t.TempDir()
	for _, dir := range []string{first, second} {
		writeFile(t, mcp(dir), `{"mcpServers":{"a2p2":{"command":"`+dir+`"}}}`)
		in(dir)
		if _, err := Install("claude", o); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{second, first} {
		in(dir)
		if rep, err := Uninstall("claude", o); err != nil || !strings.Contains(readString(t, mcp(dir)), `"`+dir+`"`) {
			t.Fatalf("%s did not get its own entry back: %v\n%s\n%s", dir, err, rep, readString(t, mcp(dir)))
		}
	}
}

func TestUninstallChangesNothingWhereTheRecordNamesAnotherFile(t *testing.T) {
	for harness, env := range map[string]string{"codex": "CODEX_HOME", "opencode": "XDG_CONFIG_HOME"} {
		t.Setenv("HOME", t.TempDir())
		o, _ := setup(t)
		o.HomeDir = ""
		first, second := t.TempDir(), t.TempDir()
		t.Setenv(env, first)
		o.Run = func(string, ...string) error { return nil }
		if _, err := Install(harness, o); err != nil {
			t.Fatal(harness, err)
		}
		t.Setenv(env, second)
		o.Run = func(cmd string, args ...string) error { t.Error(harness, "ran", cmd, args); return nil }
		if _, err := Uninstall(harness, o); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
			t.Errorf("%s: %v", harness, err)
		}
		if r, err := loadRecord(harness, o); err != nil || r == nil {
			t.Errorf("%s: the record is gone: %v", harness, err)
		}
	}
}

func TestDoctorNamesTheAgentsForWhichAWaitIsOpen(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	for _, name := range []string{"claude", "codex", "agy"} {
		if _, err := Install(name, o); err != nil {
			t.Fatal(err)
		}
	}
	claude := wakeLine(t, "claude", o)
	if c := wakeLine(t, "codex", o); c.OK || c.Status != StatusNo || c.Fix == "" {
		t.Fatalf("no wait is open: %+v", c)
	}
	o.Waiting = map[string][]string{"claude": {"cl"}, "codex": {"cx-1", "cx-2"}, "agy": {"a", "b", "c", "d", "e", "f"}}
	for name, want := range map[string]string{
		"codex": "now for cx-1, cx-2, if it runs with --notify-to (doctor cannot see that)",
		"agy":   "now for a, b, c, d, e +1 more",
	} {
		if c := wakeLine(t, name, o); !c.OK || c.Status != "" || c.Fix != "" || !strings.HasSuffix(c.Info, want) {
			t.Errorf("%s: %+v, want %q", name, c, want)
		}
	}
	if c := wakeLine(t, "claude", o); c != claude { // its hook answers for it
		t.Errorf("claude: %+v, was %+v", c, claude)
	}
}
