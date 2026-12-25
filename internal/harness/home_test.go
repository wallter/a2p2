package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// personEnv is setup where the person's own variables apply, with A2P2_HOME
// naming home, or the default home if it is "".
func personEnv(t *testing.T, home string) (Options, string) {
	t.Helper()
	o, _ := setup(t)
	user := o.HomeDir
	o.HomeDir = ""
	t.Setenv("HOME", user)
	for _, v := range []string{"CODEX_HOME", "HERMES_HOME", "XDG_CONFIG_HOME", "PI_CODING_AGENT_DIR", claudeConfigDir, "CLAUDE_PROJECT_DIR"} {
		t.Setenv(v, "")
	}
	o.StateDir = filepath.Join(t.TempDir(), "installs")
	o.Run = codexLikeCLI(user)
	t.Setenv("A2P2_HOME", home)
	return o, user
}

// codexLikeCLI is fakeCLI that also writes what --env gives, as codex mcp add does.
func codexLikeCLI(user string) func(string, ...string) error {
	run := fakeCLI(user)
	return func(cli string, args ...string) error {
		path := filepath.Join(user, ".codex", "config.toml")
		if cli == "codex" && args[1] == "remove" { // the env table goes too
			if b, err := os.ReadFile(path); err == nil {
				rest, _ := codexTables(string(b))
				return os.WriteFile(path, []byte(rest), 0o600)
			}
		}
		if err := run(cli, args...); err != nil || cli != "codex" || args[1] != "add" {
			return err
		}
		for i, a := range args {
			if a != "--env" {
				continue
			}
			key, val, _ := strings.Cut(args[i+1], "=")
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(path, append(b, "\n[mcp_servers.a2p2.env]\n"+key+" = '"+val+"'\n"...), 0o600)
		}
		return nil
	}
}

var pinned = map[string][]string{
	"codex":    {".codex", "config.toml"},
	"hermes":   {".hermes", "config.yaml"},
	"opencode": {".config", "opencode", "opencode.json"},
}

func mcpCheck(t *testing.T, name string, o Options) Check {
	t.Helper()
	for _, c := range Doctor(o) {
		if c.Name == name+" MCP server" {
			return c
		}
	}
	t.Fatalf("no MCP check for %s", name)
	return Check{}
}

func TestInstallWithAnotherA2P2HomeNamesItInTheMCPEntry(t *testing.T) {
	for name, file := range pinned {
		t.Run(name, func(t *testing.T) {
			other := filepath.Join(t.TempDir(), "other home")
			o, user := personEnv(t, other)
			if _, err := Install(name, o); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(append([]string{user}, file...)...)
			if got := readString(t, path); !strings.Contains(got, "A2P2_HOME") || !strings.Contains(got, other) {
				t.Fatalf("entry without the home:\n%s", got)
			}
			if c := mcpCheck(t, name, o); !c.OK {
				t.Fatalf("doctor does not recognise the entry: %+v", c)
			}
			for _, now := range []string{"", filepath.Join(t.TempDir(), "third")} {
				t.Setenv("A2P2_HOME", now)
				if c := mcpCheck(t, name, o); c.OK || !strings.Contains(c.Info, "another a2p2 home: "+other) {
					t.Fatalf("doctor with A2P2_HOME=%q: %+v", now, c)
				}
			}
			t.Setenv("A2P2_HOME", other)
			if _, err := Uninstall(name, o); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(path); strings.Contains(string(b), "a2p2") {
				t.Fatalf("after uninstall:\n%s", b)
			}
		})
	}
}

func TestInstallWithTheDefaultHomeNamesNone(t *testing.T) {
	for name, file := range pinned {
		for _, set := range []bool{false, true} {
			o, user := personEnv(t, "")
			if set {
				t.Setenv("A2P2_HOME", filepath.Join(user, ".a2p2")+"/")
			}
			if _, err := Install(name, o); err != nil {
				t.Fatal(err)
			}
			if got := readString(t, filepath.Join(append([]string{user}, file...)...)); strings.Contains(got, "A2P2_HOME") {
				t.Fatalf("%s, variable set %v:\n%s", name, set, got)
			}
			if c := mcpCheck(t, name, o); !c.OK {
				t.Fatalf("%s: %+v", name, c)
			}
			t.Setenv("A2P2_HOME", t.TempDir())
			if c := mcpCheck(t, name, o); c.OK || !strings.Contains(c.Info, "the default, and here it is") {
				t.Fatalf("%s: an entry for the default home seen from another: %+v", name, c)
			}
		}
	}
}

func TestCodexEntryHomeInEveryForm(t *testing.T) {
	for _, body := range []string{
		"env = { X = \"1\", A2P2_HOME = \"/h\" } # mine\n",
		"env = { \"A2P2_HOME\" = '/h' }\n",
		"env.A2P2_HOME = \"/h\"\n",
		"\n[mcp_servers.a2p2.env]\nA2P2_HOME = '/h'\n",
	} {
		lines := strings.Split(codexTable+"\n"+body, "\n")
		if got := codexEntryHome(lines, tomlLines(lines)); got != "/h" {
			t.Errorf("%q: %q", body, got)
		}
	}
}
