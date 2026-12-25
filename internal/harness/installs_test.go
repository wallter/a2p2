package harness

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestInstallNamesABackupOnlyWhenOneWasMade(t *testing.T) {
	for _, name := range hookNames {

		o, _ := setup(t)
		o.Run = fakeCLI(o.HomeDir)
		p := hookPath(name, o)
		rep, err := Install(name, o)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(p + bakSuffix); err == nil {
			t.Fatalf("%s: a backup file exists, the test no longer shows the fault", name)
		}
		if strings.Contains(rep, p+bakSuffix) {
			t.Errorf("%s: install created %s and made no backup, but the report says the file as it was before a2p2 first changed it is kept at %s:\n%s",
				name, p, p+bakSuffix, rep)
		}

		o2, _ := setup(t)
		o2.Run = fakeCLI(o2.HomeDir)
		seed(t, name, o2)
		p2 := hookPath(name, o2)
		rep2, err := Install(name, o2)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(p2 + bakSuffix); err != nil {
			t.Fatalf("%s: existing file: no backup was made", name)
		}
		if !strings.Contains(rep2, p2+bakSuffix) {
			t.Errorf("%s: existing file: the report does not name the backup that is there:\n%s", name, rep2)
		}
	}
}

func TestInstallFresh(t *testing.T) {
	for _, name := range hookNames {
		o, r := setup(t)
		rep, err := Install(name, o)
		if err != nil {
			t.Fatal(err)
		}
		if name == "codex" && !strings.Contains(rep, "/hooks") {
			t.Errorf("codex report lacks trust note: %s", rep)
		}
		if len(r.calls) != 2 || r.calls[0] != removeCall(name) || !strings.Contains(r.calls[1], "-- /opt/a2p2 mcp --harness "+name) {
			t.Errorf("%s calls = %q", name, r.calls)
		}
		if name == "claude" && !strings.Contains(r.calls[1], "--transport stdio --scope user") {
			t.Errorf("claude flags: %q", r.calls[1])
		}
		p := hookPath(name, o)
		if count(t, p, name) != ownHooks(name) {
			t.Errorf("%s: want %d entries", name, ownHooks(name))
		}
		var want any
		cmd := `/opt/a2p2 hook --harness ` + name + ` --event `
		switch name {
		case "agy":
			want = map[string]any{"a2p2": map[string]any{"PreInvocation": []any{map[string]any{"type": "command", "command": cmd + "PreInvocation", "timeout": 5.0}}}}
		default:
			want = map[string]any{"UserPromptSubmit": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": cmd + "UserPromptSubmit", "timeout": 5.0}}}}}
			for _, event := range specs[name].wake {
				want.(map[string]any)[event] = []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": wakeExec + cmd + WakeEvent, "timeout": 604800.0, map[string]string{"claude": "asyncRewake", "codex": "async"}[name]: true}}}}
			}
			if name == "claude" {
				want.(map[string]any)[PromptEvent] = []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": wakeExec + cmd + PromptEvent, "timeout": 604800.0}}}}
			}
			want = map[string]any{"hooks": want}
		}
		if got := readJSON(t, p); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v want %v", name, got, want)
		}
	}
}

func TestInvalidJSONRefused(t *testing.T) {
	for _, name := range hookNames {
		o, r := setup(t)
		p := hookPath(name, o)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("{not json"), 0o644)
		if _, err := Install(name, o); err == nil || !strings.Contains(err.Error(), "not a valid JSON") {
			t.Errorf("%s: err = %v", name, err)
		}
		if b, _ := os.ReadFile(p); string(b) != "{not json" || len(r.calls) != 0 {
			t.Errorf("%s: modified or ran commands: %q %q", name, b, r.calls)
		}
		if _, err := os.Stat(p + ".a2p2.bak"); err == nil {
			t.Errorf("%s: backup created", name)
		}
	}
}

func TestDryRunAndMissingCLI(t *testing.T) {
	for _, name := range hookNames {
		o, r := setup(t)
		o.DryRun = true
		rep, err := Install(name, o)
		if err != nil || !strings.Contains(rep, "would") {
			t.Errorf("%s: %q %v", name, rep, err)
		}
		if _, err := os.Stat(hookPath(name, o)); err == nil || len(r.calls) != 0 {
			t.Errorf("%s: dry run wrote or ran: %q", name, r.calls)
		}
		o.DryRun = false
		o.LookPath = func(string) (string, error) { return "", errors.New("nope") }
		if _, err := Install(name, o); err == nil || !strings.Contains(err.Error(), "not on PATH") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestWriteSymlinkAndMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("checks Unix file modes, which Windows does not have")
	}
	o, _ := setup(t)
	p := hookPath("claude", o)
	real := filepath.Join(t.TempDir(), "dotfiles", "settings.json")
	os.MkdirAll(filepath.Dir(real), 0o755)
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(real, []byte(`{"model":"x"}`), 0o640)
	if err := os.Symlink(real, p); err != nil {
		t.Fatal(err)
	}
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(p); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink replaced: %v %v", st, err)
	}
	st, _ := os.Stat(real)
	if st.Mode().Perm() != 0o640 || count(t, real, "claude") == 0 {
		t.Fatalf("target mode %v / not updated", st.Mode())
	}
	if _, err := os.Stat(real + ".a2p2.bak"); err != nil {
		t.Fatalf("backup not next to target: %v", err)
	}

	o2, _ := setup(t)
	if _, err := Install("codex", o2); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(hookPath("codex", o2)); st.Mode().Perm() != 0o600 {
		t.Fatalf("new file mode %v", st.Mode())
	}
}

func TestInstallReadsHookFileAfterCLI(t *testing.T) {
	o, _ := setup(t)
	p := hookPath("claude", o)
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(`{"a":1}`), 0o600)
	o.Run = func(name string, args ...string) error {
		if len(args) > 1 && args[1] == "add" {
			return os.WriteFile(p, []byte(`{"a":1,"fromCLI":true}`), 0o600)
		}
		return nil
	}
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); !strings.Contains(string(b), "fromCLI") {
		t.Fatalf("CLI write lost: %s", b)
	}
}
