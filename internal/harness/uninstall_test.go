package harness

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestExistingSurvivesIdempotentInstallAndUninstall(t *testing.T) {
	for _, name := range hookNames {
		o, r := setup(t)
		body := seed(t, name, o)
		p := hookPath(name, o)
		var orig any
		json.Unmarshal([]byte(body), &orig)

		if _, err := Install(name, o); err != nil {
			t.Fatal(err)
		}
		if _, err := Install(name, o); err != nil {
			t.Fatal(err)
		}
		if count(t, p, name) != ownHooks(name) {
			t.Errorf("%s: duplicated after double install", name)
		}
		if b, _ := os.ReadFile(p + ".a2p2.bak"); string(b) != body {
			t.Errorf("%s: backup wrong: %s", name, b)
		}
		if b, _ := os.ReadFile(p); (name != "agy" && !strings.Contains(string(b), "1.50")) || !strings.Contains(string(b), "echo hi") || !strings.Contains(string(b), `"other"`) {
			t.Errorf("%s: unrelated content lost: %s", name, b)
		}
		r.calls = nil
		if _, err := Uninstall(name, o); err != nil {
			t.Fatal(err)
		}
		if got := readJSON(t, p); !reflect.DeepEqual(got, orig) {
			t.Errorf("%s: uninstall did not restore: %v", name, got)
		}

		if b, _ := os.ReadFile(p); string(b) != body {
			t.Errorf("%s: not restored exactly: %s", name, b)
		}
		if _, err := os.Stat(p + ".a2p2.bak"); err == nil {
			t.Errorf("%s: backup left behind", name)
		}
		if len(r.calls) != 1 || r.calls[0] != removeCall(name) {
			t.Errorf("%s: uninstall calls %q", name, r.calls)
		}
	}
}

func TestUninstallKeepsTheRecordWhenMcpRemoveFails(t *testing.T) {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	reg := filepath.Join(append([]string{o.HomeDir}, specs["claude"].mcpFile...)...)

	inner := fakeCLI(o.HomeDir)
	o.Run = func(cli string, args ...string) error {
		if len(args) >= 2 && args[1] == "remove" {
			return errors.New("boom")
		}
		return inner(cli, args...)
	}
	if _, err := Uninstall("claude", o); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if b, err := os.ReadFile(reg); err != nil || !strings.Contains(string(b), `"a2p2"`) {
		t.Fatalf("the registration a2p2 added is gone (%v), nothing left to retry: %s", err, b)
	}
	r, err := loadRecord("claude", o)
	if err != nil {
		t.Fatal(err)
	}
	if r == nil {
		t.Fatal("mcp remove failed and the MCP server is still registered with claude, " +
			"but the install record was dropped: a second uninstall says a2p2 did not " +
			"install into claude and removes nothing, so the registration cannot be undone")
	}
}

func TestUninstallRetriesAfterTheRegistrationCouldNotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file of mode 0")
	}
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	reg := filepath.Join(append([]string{o.HomeDir}, specs["claude"].mcpFile...)...)
	inner := fakeCLI(o.HomeDir)
	o.Run = func(cli string, args ...string) error {
		if len(args) >= 2 && args[1] == "remove" {

			if err := os.Chmod(reg, 0); err != nil {
				return err
			}
			return errors.New("boom")
		}
		return inner(cli, args...)
	}
	if _, err := Uninstall("claude", o); err == nil || !strings.Contains(err.Error(), "the install record is kept") {
		t.Fatalf("uninstall with the file unreadable: %v", err)
	}
	if r, err := loadRecord("claude", o); err != nil || r == nil {
		t.Fatalf("the record was dropped: %v", err)
	}
	if err := os.Chmod(reg, 0o600); err != nil {
		t.Fatal(err)
	}
	o.Run = inner
	if _, err := Uninstall("claude", o); err != nil {
		t.Fatalf("second uninstall: %v", err)
	}
	if b, _ := os.ReadFile(reg); strings.Contains(string(b), `"a2p2"`) {
		t.Fatalf("the registration stayed: %s", b)
	}
	if r, err := loadRecord("claude", o); err != nil || r != nil {
		t.Fatalf("the record stayed: %+v %v", r, err)
	}
}

func TestUninstallLeavesTheWholeHomeAsItWasBeforeInstall(t *testing.T) {
	for _, name := range hookNames {
		for _, seeded := range []bool{false, true} {
			o, _ := setup(t)
			o.Run = fakeCLI(o.HomeDir)
			if seeded {
				seed(t, name, o)
				reg := filepath.Join(append([]string{o.HomeDir}, specs[name].mcpFile...)...)
				os.MkdirAll(filepath.Dir(reg), 0o755)

				b, _ := json.MarshalIndent(map[string]any{"theme": "dark",
					"mcpServers": map[string]any{"other": map[string]any{"command": "x"}}}, "", "  ")
				body := string(b)
				if name == "codex" {
					body = "model = \"o3\"\n\n[mcp_servers.other]\ncommand = \"x\"\n"
				}
				os.WriteFile(reg, []byte(body), 0o644)
			}
			before := tree(t, o.HomeDir)
			if _, err := Install(name, o); err != nil {
				t.Fatal(err)
			}
			installed := tree(t, o.HomeDir)
			if reflect.DeepEqual(installed, before) {
				t.Fatalf("%s: install changed nothing", name)
			}

			if _, err := Install(name, o); err != nil {
				t.Fatal(err)
			}
			if again := tree(t, o.HomeDir); !reflect.DeepEqual(again, installed) {
				t.Fatalf("%s seeded=%v: a second install changed the home", name, seeded)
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
		}
	}
}

// On macOS a home under /var is one: /var is a link to /private/var.
func TestUninstallRemovesTheFoldersItMadeInAHomeBehindALink(t *testing.T) {
	for _, name := range hookNames {
		o, _ := setup(t)
		link := filepath.Join(t.TempDir(), "home")
		if err := os.Symlink(o.HomeDir, link); err != nil {
			t.Fatal(err)
		}
		o.HomeDir = link
		o.Run = fakeCLI(o.HomeDir)
		if _, err := Install(name, o); err != nil {
			t.Fatal(err)
		}
		rep, err := Uninstall(name, o)
		if err != nil {
			t.Fatal(err)
		}
		left, err := os.ReadDir(link)
		if err != nil || len(left) > 0 {
			t.Errorf("%s: uninstall left %v (%v)\n%s", name, left, err, rep)
		}
	}
}

func TestBrokenMCPRegistrationSurvivesFailedRemoval(t *testing.T) {
	for name, fields := range map[string]string{
		"disabled":      "args = ['mcp']\nenabled = false",
		"wrong command": "args = ['status']",
	} {
		t.Run(name, func(t *testing.T) {
			o, _ := setup(t)
			o.Run = fakeCLI(o.HomeDir)
			if _, err := Install("codex", o); err != nil {
				t.Fatal(err)
			}
			path, err := codexConfig(o)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, codexTable+"\ncommand = '/opt/a2p2'\n"+fields+"\n")
			remove := o.Run
			o.Run = func(string, ...string) error { return errors.New("remove unavailable") }
			if report, err := Uninstall("codex", o); err != nil || !strings.Contains(report, "still registered") {
				t.Fatalf("first removal: %s %v", report, err)
			}
			if r, err := loadRecord("codex", o); err != nil || r == nil {
				t.Fatalf("lost record: %v", err)
			}
			o.Run = remove
			if _, err := Uninstall("codex", o); err != nil {
				t.Fatal(err)
			}
			if r, err := loadRecord("codex", o); err != nil || r != nil {
				t.Fatalf("record after retry: %v", err)
			}
		})
	}
}
