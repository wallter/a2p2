package harness

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// forget removes the install records, as deleting the a2p2 home does.
func forget(t *testing.T, o Options) {
	t.Helper()
	if err := os.RemoveAll(o.StateDir); err != nil {
		t.Fatal(err)
	}
}

func TestUninstallWithoutARecordRemovesWhatRunsA2p2(t *testing.T) {
	for _, name := range Names {
		o, _ := setup(t)
		if _, hooked := specs[name]; hooked {
			o.Run = fakeCLI(o.HomeDir)
			seed(t, name, o)
		} else {
			seedFile(t, name, o)
		}
		before := tree(t, o.HomeDir)
		if _, err := Install(name, o); err != nil {
			t.Fatal(err)
		}
		forget(t, o)
		rep, err := Uninstall(name, o)
		if err != nil {
			t.Fatal(err)
		}
		after := tree(t, o.HomeDir)
		for _, folder := range []string{".config/opencode/plugins", ".hermes/plugins"} { // empty; whether a2p2 made them is not known
			if _, was := before[folder]; !was {
				delete(after, folder)
			}
		}
		if !reflect.DeepEqual(after, before) {
			for k, v := range after {
				if before[k] != v {
					t.Errorf("%s: %s is %q, was %q\n%s", name, k, v, before[k], rep)
				}
			}
			for k := range before {
				if _, ok := after[k]; !ok {
					t.Errorf("%s: %s is gone\n%s", name, k, rep)
				}
			}
		}
		if again, err := Uninstall(name, o); err != nil || !strings.Contains(again, "nothing to remove") {
			t.Errorf("%s: a second time: %q %v", name, again, err)
		}
	}
}

func TestUninstallWithNothingThereLooksAtNoFileOfTheHarness(t *testing.T) {
	for _, name := range Names {
		o, r := setup(t)
		if _, hooked := specs[name]; hooked {
			writeFile(t, hookPath(name, o), "{ not json")
		} else {
			writeFile(t, adapterPath(t, name, o), "{ not json")
		}
		before := tree(t, o.HomeDir)
		rep, err := Uninstall(name, o)
		if err != nil || !strings.Contains(rep, "nothing to remove") || len(r.calls) != 0 || !reflect.DeepEqual(tree(t, o.HomeDir), before) {
			t.Errorf("%s: %q %v %q", name, rep, err, r.calls)
		}
	}
}

func TestUninstallAllTakesEveryHarness(t *testing.T) {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	for _, name := range []string{"claude", "codex", "pi"} {
		if _, err := Install(name, o); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := UninstallAll(o)
	if err != nil {
		t.Fatalf("%v\n%s", err, rep)
	}
	for _, part := range []string{"claude:\n", "codex:\n", "pi:\n", "nothing of a2p2 in agy, opencode, hermes"} {
		if !strings.Contains(rep, part) {
			t.Errorf("no %q in\n%s", part, rep)
		}
	}
	if left := tree(t, o.HomeDir); len(left) != 1 {
		t.Errorf("left %v", left)
	}
}

func TestUninstallAllFailsWhereSomethingStays(t *testing.T) {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	for _, name := range []string{"claude", "codex"} {
		if _, err := Install(name, o); err != nil {
			t.Fatal(err)
		}
	}
	o.LookPath = func(f string) (string, error) {
		if f == "claude" {
			return "", os.ErrNotExist
		}
		return "/bin/" + f, nil
	}
	rep, err := UninstallAll(o)
	if err == nil || !strings.Contains(err.Error(), "claude") || strings.Contains(err.Error(), "codex") {
		t.Errorf("%v\n%s", err, rep)
	}
	if !strings.Contains(rep, "claude is not on PATH") {
		t.Errorf("%s", rep)
	}
	if count(t, hookPath("codex", o), "codex") != 0 {
		t.Error("codex was not uninstalled")
	}
}

func TestUninstallAllNamesAnotherClaudeFolderThatStays(t *testing.T) {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	other := filepath.Join(o.HomeDir, "work")
	if err := saveRecord(&record{Harness: "claude-0a0a0a0a", File: filepath.Join(other, ".claude.json")}, o); err != nil {
		t.Fatal(err)
	}
	rep, err := UninstallAll(o)
	if want := "CLAUDE_CONFIG_DIR=" + other + " a2p2 uninstall claude"; err == nil || !strings.Contains(rep, want) {
		t.Errorf("no %q: %v\n%s", want, err, rep)
	}
}
