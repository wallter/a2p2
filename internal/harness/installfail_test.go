package harness

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func mcpPath(name string, o Options) string {
	return filepath.Join(append([]string{o.HomeDir}, specs[name].mcpFile...)...)
}

// addFails is a stand-in harness program whose mcp add stops working.
func addFails(o *Options) {
	inner := o.Run
	o.Run = func(cli string, args ...string) error {
		if len(args) >= 2 && args[1] == "add" {
			return errors.New("exit status 1: line one\nline two")
		}
		return inner(cli, args...)
	}
}

func a2p2Entry(t *testing.T, name string, o Options) string {
	t.Helper()
	_, had, entry, err := cliEntry(name, o)
	if err != nil || !had {
		t.Fatalf("%s: no a2p2 entry (%v)", name, err)
	}
	return strings.Join(strings.Fields(entry), "")
}

func TestAFailedMcpAddPutsBackTheEntryThatWasThere(t *testing.T) {
	mine := map[string]string{
		"claude": `{"theme":"dark","mcpServers":{"a2p2":{"command":"/mine","args":["x"]}}}`,
		"codex":  "model = \"o3\"\n\n[mcp_servers.a2p2]\ncommand = \"/mine\"\n",
		"agy":    `{"mcpServers":{"a2p2":{"command":"/mine","args":["x"]}}}`,
	}
	for _, name := range hookNames {
		o, _ := setup(t)
		o.Run = fakeCLI(o.HomeDir)
		writeFile(t, mcpPath(name, o), mine[name])
		was := a2p2Entry(t, name, o)
		addFails(&o)
		rep, err := Install(name, o)
		if err == nil || rep != "" {
			t.Fatalf("%s: %q %v", name, rep, err)
		}
		for _, part := range []string{"line one\nline two", "is back", "run: a2p2 install " + name} {
			if !strings.Contains(err.Error(), part) {
				t.Errorf("%s: no %q in %v", name, part, err)
			}
		}
		if !errors.As(err, new(LinedError)) {
			t.Errorf("%s: the lines of the harness program are not kept: %v", name, err)
		}
		if now := a2p2Entry(t, name, o); now != was {
			t.Errorf("%s: the entry is %s, was %s", name, now, was)
		}
		if r, err := loadRecord(name, o); err != nil || r != nil {
			t.Errorf("%s: a record of an install that did not happen: %+v %v", name, r, err)
		}
	}
}

func TestAFailedMcpAddOfASecondInstallKeepsTheFirst(t *testing.T) {
	for _, name := range hookNames {
		o, _ := setup(t)
		o.Run = fakeCLI(o.HomeDir)
		if _, err := Install(name, o); err != nil {
			t.Fatal(err)
		}
		was := a2p2Entry(t, name, o)
		addFails(&o)
		o.Binary = "/new/a2p2"
		if _, err := Install(name, o); err == nil || !strings.Contains(err.Error(), "is back") {
			t.Fatalf("%s: %v", name, err)
		}
		if now := a2p2Entry(t, name, o); now != was {
			t.Errorf("%s: the entry is %s, was %s", name, now, was)
		}
		if r, err := loadRecord(name, o); err != nil || r == nil {
			t.Errorf("%s: the record of the first install is gone: %v", name, err)
		}
	}
}

func TestAFailedFirstMcpAddWithNoEntryLeavesNoRecord(t *testing.T) {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	addFails(&o)
	if _, err := Install("claude", o); err == nil || !strings.Contains(err.Error(), "no a2p2 entry was there before") {
		t.Fatal(err)
	}
	if left := tree(t, o.HomeDir); len(left) != 1 {
		t.Errorf("install left %v", left)
	}
	if r, _ := loadRecord("claude", o); r != nil {
		t.Errorf("record %+v", r)
	}
}

func TestInstallChangesNothingWhereASettingsFolderCannotBeWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a folder of mode 500")
	}
	for _, name := range Names {
		o, r := setup(t)
		file := hookPath
		if a, ok := adapters[name]; ok {
			file = func(string, Options) string { p, _ := a.path(o); return p }
		}
		dir := filepath.Dir(file(name, o))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		before := tree(t, o.HomeDir)
		_, err := Install(name, o)
		if err == nil || !strings.Contains(err.Error(), "cannot write in "+dir) || !strings.Contains(err.Error(), "a2p2 install "+name) {
			t.Errorf("%s: %v", name, err)
		}
		if len(r.calls) != 0 {
			t.Errorf("%s: ran %q before it saw that", name, r.calls)
		}
		if !reflect.DeepEqual(tree(t, o.HomeDir), before) {
			t.Errorf("%s: changed the home", name)
		}
		if rec, _ := loadRecord(name, o); rec != nil {
			t.Errorf("%s: left a record", name)
		}
	}
}

func TestInstallSaysThatTheSettingsTurnAllHooksOff(t *testing.T) {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	writeFile(t, hookPath("claude", o), `{"disableAllHooks":true}`)
	rep, err := Install("claude", o)
	if err != nil || !strings.Contains(rep, `"disableAllHooks" is on in `+hookPath("claude", o)) {
		t.Errorf("claude: %v\n%s", err, rep)
	}
	o, _ = setup(t)
	o.Run = fakeCLI(o.HomeDir)
	writeFile(t, hookPath("agy", o), `{"a2p2":{"enabled":false}}`)
	if rep, err := Install("agy", o); err != nil || !strings.Contains(rep, "the a2p2 hook is disabled") {
		t.Errorf("agy: %v\n%s", err, rep)
	}
}
