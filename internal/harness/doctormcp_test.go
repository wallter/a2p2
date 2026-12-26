package harness

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorChecksTheFileAdapters(t *testing.T) {
	o, _ := setup(t)
	o.LookPath = func(f string) (string, error) {
		if _, ok := adapters[f]; !ok && f != "opencode" && f != "hermes" && f != "pi" {
			return "", errors.New("no")
		}
		return f, nil
	}
	checks := func() map[string]Check {
		m := map[string]Check{}
		for _, c := range Doctor(o) {
			if !strings.HasSuffix(c.Name, "wakes when idle") { // wakecheck_test.go
				m[c.Name] = c
			}
		}
		return m
	}
	cs := checks()
	if len(cs) != 3 {
		t.Fatalf("checks: %+v", cs)
	}
	for _, name := range fileNames { // the same row as for a harness with hooks
		if c := cs[name]; !c.OK || !strings.Contains(c.Info, "not connected (to connect: a2p2 install "+name+")") {
			t.Errorf("before: %+v", cs)
		}
	}
	for _, name := range fileNames {
		if _, err := Install(name, o); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range checks() {
		if !c.OK || !strings.Contains(c.Info, "MCP server registered with ") {
			t.Errorf("installed: %+v", c)
		}
	}
	o.Binary = "/other/a2p2"
	for _, c := range checks() {
		if c.OK || !strings.Contains(c.Info, "different") || c.Fix == "" {
			t.Errorf("other binary: %+v", c)
		}
	}
	o2, _ := setup(t)
	o2.LookPath = o.LookPath
	jsonc := filepath.Join(filepath.Dir(adapterPath(t, "opencode", o2)), "opencode.jsonc")
	writeFile(t, jsonc, "{\n  // mine\n  \"mcp\": {\"a2p2\": {\"command\": [\"/opt/a2p2\", \"mcp\",], /* x */},},\n  \"s\": \"// not a comment\",\n}\n")
	if ok, cmd, err := opencodeFind(o2); !ok || cmd != "/opt/a2p2" || err != nil {
		t.Fatalf("jsonc: %v %q %v", ok, cmd, err)
	}
	var v map[string]any
	if err := json.Unmarshal(blank([]byte(`{"a":"x//y","b":[1,2,],}`)), &v); err != nil || v["a"] != "x//y" {
		t.Fatalf("strip: %v %v", v, err)
	}
}

func TestDoctorRequiresACommandInFileRegistrations(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"opencode", `{"mcp":{"a2p2":{"type":"local","command":[]}}}`},
		{"opencode", `{"mcp":{"a2p2":{"command":[""]}}}`},
		{"opencode", `{"mcp":{"a2p2":{"command":["   "]}}}`},
		{"opencode", `{"mcp":{"a2p2":{"type":"local","command":"a2p2"}}}`},
		{"hermes", "mcp_servers:\n  a2p2:\n    args: [mcp]\n"},
		{"hermes", "mcp_servers:\n  a2p2:\n    command: \"\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, _ := setup(t)
			path := adapterPath(t, tc.name, o)
			writeFile(t, path, tc.body)
			c := adapters[tc.name].doctor(tc.name, o)
			if c.OK || c.NotConnected || !strings.Contains(c.Info, "command") || c.Fix != "a2p2 install "+tc.name {
				t.Fatalf("incomplete registration: %+v", c)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != tc.body {
				t.Fatal("doctor changed the entry")
			}
		})
	}
}

func TestDoctorChecksMCPLaunchWithoutRunningIt(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"claude", `{"mcpServers":{"a2p2":{"args":["mcp"]}}}`, "command"},
		{"claude", `{"mcpServers":{"a2p2":{"command":"/opt/a2p2","args":["status","mcp"]}}}`, "subcommand"},
		{"claude", `{"mcpServers":{"a2p2":{"command":"/opt/a2p2","args":["mcp","--name","custom"]},"other":{"command":42}}}`, ""},
		{"claude", `{"mcpServers":{"a2p2":{"command":"/opt/a2p2","args":["mcp"],"disabled":true}}}`, "disabled"},
		{"agy", `{"mcpServers":{"a2p2":{"command":"/opt/a2p2","args":[]}}}`, "subcommand"},
		{"agy", `{"mcpServers":{"a2p2":{"command":"/opt/a2p2","args":["mcp"],"disabled":true}}}`, "disabled"},
		{"codex", codexTable + "\ncommand = '/opt/a2p2'\nargs = ['status']\n", "subcommand"},
		{"codex", codexTable + "\ncommand = '/opt/a2p2'\nargs = [ # launch\n  'mcp',\n  '--name','custom']\n", ""},
		{"codex", codexTable + "\ncommand = '/opt/a2p2'\nargs = ['mcp']\nenabled = false # paused\n", "disabled"},
		{"codex", codexTable + "\nargs = ['mcp']\n", "command"},
		{"opencode", `{"mcp":{"a2p2":{"command":["/opt/a2p2","version"]}}}`, "subcommand"},
		{"opencode", `{"mcp":{"a2p2":{"command":["/opt/a2p2","mcp"],"enabled":false}}}`, "disabled"},
		{"hermes", "mcp_servers:\n  a2p2:\n    command: /opt/a2p2\n    args: [mcp] # inline\n", ""},
		{"hermes", "mcp_servers:\n  a2p2:\n    command: /opt/a2p2\n    args: [status, mcp]\n", "subcommand"},
		{"hermes", "mcp_servers:\n  a2p2:\n    command: /opt/a2p2\n    args: # start\n      - 'mcp' # command\n      - --name\n      - custom\n", ""},
		{"hermes", "mcp_servers:\n  a2p2:\n    env:\n      command: /opt/a2p2\n      args: [mcp]\n", "command"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, _ := setup(t)
			o.LookPath = func(f string) (string, error) {
				if f == tc.name {
					return f, nil
				}
				return "", os.ErrNotExist
			}
			o.Run = func(string, ...string) error { t.Fatal("doctor ran a harness"); return nil }
			var path string
			if sp, ok := specs[tc.name]; ok {
				path = filepath.Join(append([]string{o.HomeDir}, sp.mcpFile...)...)
			} else {
				path = adapterPath(t, tc.name, o)
			}
			writeFile(t, path, tc.body)
			for _, c := range Doctor(o) {
				if c.Name != tc.name+" MCP server" {
					continue
				}
				if c.OK != (tc.want == "") || c.NotConnected || !strings.Contains(c.Info, tc.want) {
					t.Fatalf("want %q: %+v", tc.want, c)
				}
				if tc.want == "disabled" && strings.Contains(c.Fix, "install") {
					t.Fatal("suggested reinstall for disabled entry")
				}
				if got, err := os.ReadFile(path); err != nil || string(got) != tc.body {
					t.Fatal("doctor changed configuration")
				}
				return
			}
			t.Fatal("missing diagnostic")
		})
	}
}

func TestInstallLeavesTheAskForANewSessionToTheCommand(t *testing.T) {
	for _, name := range Names {
		o, _ := setup(t)
		o.Run = fakeCLI(o.HomeDir)
		if rep, err := Install(name, o); err != nil || strings.Contains(rep, "new session") {
			t.Errorf("%s: %v\n%s", name, err, rep)
		}
	}
}
