package harness

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var fileNames = Names[len(hookNames):]

func adapterPath(t *testing.T, name string, o Options) string {
	t.Helper()
	p, err := adapters[name].path(o)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func writeFile(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func seedFile(t *testing.T, name string, o Options) {
	t.Helper()
	switch name {
	case "opencode":
		main := adapterPath(t, name, o)
		writeFile(t, main+"c", opencodeJSONC)
		writeFile(t, main, `{"theme":"dark","n":1.50,"mcp":{"other":{"type":"remote","url":"https://x"}}}`)
	case "hermes":
		writeFile(t, adapterPath(t, name, o), hermesSeed)
	case "pi":
		writeFile(t, filepath.Join(filepath.Dir(adapterPath(t, name, o)), "extensions", "mine.js"), "export default () => {}\n")
		writeFile(t, adapterPath(t, name, o), `{"mcpServers":{"other":{"command":"x"}}}`)
	}
}

func TestFileAdapterUninstallLeavesTheWholeHomeAsItWasBeforeInstall(t *testing.T) {
	for _, name := range fileNames {
		for _, seeded := range []bool{false, true} {
			o, r := setup(t)
			if seeded {
				seedFile(t, name, o)
			}
			before := tree(t, o.HomeDir)
			for range 2 {
				if _, err := Install(name, o); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
			}
			if reflect.DeepEqual(tree(t, o.HomeDir), before) {
				t.Fatalf("%s: install changed nothing", name)
			}
			if name == "opencode" && !seeded {
				p := adapterPath(t, name, o)
				b, _ := os.ReadFile(p)
				writeFile(t, p, strings.Replace(string(b), "{", `{"$schema":"https://opencode.ai/config.json",`, 1))
			}
			rep, err := Uninstall(name, o)
			if err != nil {
				t.Fatal(err)
			}
			after := tree(t, o.HomeDir)
			for k, v := range before {
				if after[k] != v {
					t.Errorf("%s seeded=%v: %s is %q after uninstall, was %q\n%s", name, seeded, k, after[k], v, rep)
				}
			}
			for k, v := range after {
				if _, ok := before[k]; !ok {
					t.Errorf("%s seeded=%v: uninstall left %s: %q\n%s", name, seeded, k, v, rep)
				}
			}
			if len(r.calls) != 0 {
				t.Errorf("%s: ran a harness CLI: %q", name, r.calls)
			}
		}
	}
}

func TestFileAdapterDryRunAndMissingCLI(t *testing.T) {
	for _, name := range fileNames {
		o, _ := setup(t)
		o.DryRun = true
		before := tree(t, o.HomeDir)
		rep, err := Install(name, o)
		if err != nil || !strings.HasPrefix(rep, "would ") {
			t.Errorf("%s: %q %v", name, rep, err)
		}
		if !reflect.DeepEqual(tree(t, o.HomeDir), before) {
			t.Errorf("%s: dry run wrote", name)
		}
		o.DryRun = false
		Install(name, o)
		o.DryRun = true
		mid := tree(t, o.HomeDir)
		if rep, err := Uninstall(name, o); err != nil || !strings.Contains(rep, "would remove") {
			t.Errorf("%s: %q %v", name, rep, err)
		}
		if !reflect.DeepEqual(tree(t, o.HomeDir), mid) {
			t.Errorf("%s: dry-run uninstall wrote", name)
		}
		o.LookPath = func(string) (string, error) { return "", errors.New("nope") }
		if _, err := Install(name, o); err == nil || !strings.Contains(err.Error(), "not on PATH") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestUninstallPutsBackSettingsWithAnEmptyListOfServers(t *testing.T) {
	for name, texts := range map[string][]string{
		"pi":       {`{"mcpServers":{}}`, "{\n  \"theme\": \"x\",\n  \"mcpServers\": {}\n}\n"},
		"opencode": {`{"mcp":{}}`, `{"mcp":{"servers":{}}}`},
	} {
		for _, text := range texts {
			o, _ := setup(t)
			p := adapterPath(t, name, o)
			writeFile(t, p, text)
			before := tree(t, o.HomeDir)
			for range 2 {
				must(Install(name, o))
			}
			rep := must(Uninstall(name, o))
			if got := tree(t, o.HomeDir); !reflect.DeepEqual(got, before) {
				t.Errorf("%s: %s is %q\n%s", name, text, readString(t, p), rep)
			}

			// What the person changed meanwhile stays, and so does the backup.
			must(Install(name, o))
			writeFile(t, p, strings.Replace(readString(t, p), "{", `{"mine":1,`, 1))
			rep = must(Uninstall(name, o))
			if got := readString(t, p); !strings.Contains(got, "mine") || readString(t, p+bakSuffix) != text || !strings.Contains(rep, "has changed since") {
				t.Errorf("%s: %s\n%s", name, got, rep)
			}
		}
	}
}
