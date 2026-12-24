package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexInstallApprovesNothingAndSaysHowToDoItByHand(t *testing.T) {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	path, _ := codexConfig(o)
	rep, err := Install("codex", o)
	if err != nil || !strings.Contains(rep, "a2p2 approves none") ||
		!strings.Contains(rep, `default_tools_approval_mode = "approve"`) || !strings.Contains(rep, codexTable) {
		t.Fatalf("%v %s", err, rep)
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "approval") {
		t.Fatalf("config.toml after a plain install approves tools:\n%s", b)
	}
}

func TestCodexEditsLeaveTextThatLooksLikeTheTableAlone(t *testing.T) {
	o, _ := setup(t)
	path, _ := codexConfig(o)

	o.Run = func(cli string, args ...string) error {
		b, _ := os.ReadFile(path)
		s := string(b)
		switch args[1] {
		case "add":
			s += codexTable + "\ncommand = \"/opt/a2p2\"\n"
		case "remove":
			if i := strings.LastIndex(s, codexTable+"\n"); i > strings.LastIndex(s, "'''") {
				s = s[:i]
			}
		}
		return os.WriteFile(path, []byte(s), 0o600)
	}
	mine := "[profiles.notes]\ntext = \"\"\"\n" + codexTable + "\ncommand = \"/elsewhere/a2p2\"\nnote = \"keep\"\n\"\"\"\n" +
		"list = [\n  \"a\",\n  [\"b\"],\n]\nlit = '''\n" + codexTable + "\n'''\n"
	writeFile(t, path, mine)
	if found, cmd, _ := registered("codex", o); found || cmd != "" {
		t.Fatalf("text read as a registration: %v %q", found, cmd)
	}
	if file, had, prior, _ := cliEntry("codex", o); had || prior != "" {
		t.Fatalf("text recorded as the prior entry of %s: %q", file, prior)
	}
	if _, err := Install("codex", o); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(b), mine) || !strings.Contains(string(b)[len(mine):], codexTable+"\n") {
		t.Fatalf("install wrote into the text or missed the table:\n%s", b)
	}
	if _, err := Uninstall("codex", o); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != mine {
		t.Fatalf("uninstall changed the text:\n%s\nwant:\n%s", b, mine)
	}
}

func TestCodexConfigFollowsCodexHome(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	o := Options{}
	if p, err := codexConfig(o); err != nil || p != filepath.Join(dir, "config.toml") {
		t.Fatalf("%q %v", p, err)
	}
	if p, err := configFile(o, specs["codex"].file); err != nil || p != filepath.Join(dir, "hooks.json") {
		t.Fatalf("hooks: %q %v", p, err)
	}
	path := filepath.Join(dir, "config.toml")
	writeFile(t, path, codexTable+"\ncommand = \"/opt/a2p2\"\n")
	if found, cmd, _ := registered("codex", o); !found || cmd != "/opt/a2p2" {
		t.Fatalf("doctor read another file: %v %q", found, cmd)
	}
}

func TestCodexEditsReadValidTOMLRight(t *testing.T) {
	o, _ := setup(t)
	path, _ := codexConfig(o)
	other := "[mcp_servers.other]\nnote = \"x\"\n"
	writeFile(t, path, "a = [\"\"\"x\"\"\"\", '''y''''']\n"+
		"[ mcp_servers.\"a2p2\" ] # a2p2\ncommand = \"/opt/a2p2\"\n"+other)
	if found, cmd, _ := registered("codex", o); !found || cmd != "/opt/a2p2" {
		t.Fatalf("registered: %v %q", found, cmd)
	}
	if _, table := codexTables(string(must(os.ReadFile(path)))); !strings.Contains(table, "command") || strings.Contains(table, "other") {
		t.Fatalf("recorded table: %q", table)
	}
}
