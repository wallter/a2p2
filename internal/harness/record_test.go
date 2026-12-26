package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func userEntry(t *testing.T, name string, o Options) (check func() bool) {
	t.Helper()
	switch name {
	case "claude", "agy", "pi":
		p := filepath.Join(append([]string{o.HomeDir}, specs[name].mcpFile...)...)
		if name == "pi" {
			p = adapterPath(t, name, o)
		}
		writeFile(t, p, `{"theme":"dark","mcpServers":{"a2p2":{"command":"/usr/local/bin/mine","args":["--x"],"env":{"K":"v"}},"other":{"command":"o"}}}`)
		return func() bool {
			var d struct {
				MCPServers map[string]any `json:"mcpServers"`
			}
			b, _ := os.ReadFile(p)
			json.Unmarshal(b, &d)
			return reflect.DeepEqual(d.MCPServers["a2p2"], map[string]any{"command": "/usr/local/bin/mine", "args": []any{"--x"}, "env": map[string]any{"K": "v"}}) &&
				d.MCPServers["other"] != nil
		}
	case "codex":
		p := filepath.Join(append([]string{o.HomeDir}, specs[name].mcpFile...)...)
		table := "[mcp_servers.a2p2]\ncommand = \"/usr/local/bin/mine\"\n\n[mcp_servers.a2p2.env]\nK = \"v\"\n"
		writeFile(t, p, "model = \"o3\"\n\n"+table)
		return func() bool {
			b, _ := os.ReadFile(p)
			return strings.Contains(string(b), table) && strings.Count(string(b), "[mcp_servers.a2p2]") == 1 &&
				!strings.Contains(string(b), "/opt/a2p2") && strings.Contains(string(b), "model = \"o3\"\n")
		}
	case "opencode":
		p := adapterPath(t, name, o)
		writeFile(t, p, `{"mcp":{"a2p2":{"type":"remote","url":"https://mine.example"}}}`)
		return func() bool {
			m, _ := readJSON(t, p).(map[string]any)["mcp"].(map[string]any)
			return reflect.DeepEqual(m["a2p2"], map[string]any{"type": "remote", "url": "https://mine.example"})
		}
	case "hermes":
		p := adapterPath(t, name, o)
		writeFile(t, p, "mcp_servers:\n  a2p2:\n    command: /usr/local/bin/mine # mine\n")
		return func() bool {
			ok, cmd, _ := hermesFind(o)
			b, _ := os.ReadFile(p)
			return ok && cmd == "/usr/local/bin/mine" && strings.Contains(string(b), "/usr/local/bin/mine # mine")
		}
	}
	return nil
}

func TestUninstallPutsBackTheEntryNamedA2P2ThatInstallReplaced(t *testing.T) {
	for _, name := range Names {
		for _, edited := range []bool{false, true} {
			o, _ := setup(t)
			o.Run = fakeCLI(o.HomeDir)
			back := userEntry(t, name, o)
			rep, err := Install(name, o)
			if err != nil || !strings.Contains(rep, "uninstall puts it back") {
				t.Fatalf("%s: %v %s", name, err, rep)
			}
			if back() {
				t.Fatalf("%s: install did not replace the entry", name)
			}
			Install(name, o)
			if edited {
				switch name {
				case "claude", "agy", "pi":
					p := filepath.Join(append([]string{o.HomeDir}, specs[name].mcpFile...)...)
					if name == "pi" {
						p = adapterPath(t, name, o)
					}
					d := readJSON(t, p).(map[string]any)
					d["later"] = true
					b, _ := json.Marshal(d)
					writeFile(t, p, string(b))
				case "codex":
					p := filepath.Join(append([]string{o.HomeDir}, specs[name].mcpFile...)...)
					b, _ := os.ReadFile(p)
					writeFile(t, p, "later = 1\n"+string(b))
				case "opencode":
					p := adapterPath(t, name, o)
					d := readJSON(t, p).(map[string]any)
					d["mcp"].(map[string]any)["later"] = map[string]any{"type": "remote", "url": "https://later"}
					b, _ := json.Marshal(d)
					writeFile(t, p, string(b))
				case "hermes":
					p := adapterPath(t, name, o)
					b, _ := os.ReadFile(p)
					writeFile(t, p, string(b)+"  later:\n    command: later\n")
				}
			}
			rep, err = Uninstall(name, o)
			if err != nil {
				t.Fatal(err)
			}
			if !back() {
				p := filepath.Join(append([]string{o.HomeDir}, specs[name].mcpFile...)...)
				if adapters[name].path != nil {
					p = adapterPath(t, name, o)
				}
				b, _ := os.ReadFile(p)
				t.Fatalf("%s edited=%v: the person's entry is not back:\n%s\n%s", name, edited, b, rep)
			}
			if r, _ := loadRecord(name, o); r != nil {
				t.Errorf("%s: record left", name)
			}
			if edited {
				p := filepath.Join(append([]string{o.HomeDir}, specs[name].mcpFile...)...)
				if adapters[name].path != nil {
					p = adapterPath(t, name, o)
				}
				if b, _ := os.ReadFile(p); !strings.Contains(string(b), "later") {
					t.Errorf("%s: the later edit is gone:\n%s", name, b)
				}
			}
			if edited && adapters[name].path != nil {
				p := adapterPath(t, name, o)
				if _, err := os.Stat(p + bakSuffix); err != nil || !strings.Contains(rep, "kept "+p+bakSuffix) {
					t.Errorf("%s: the backup of a changed file was not kept: %v\n%s", name, err, rep)
				}
			}
		}
	}
}

func TestUninstallWithoutARecordKeepsAnEntryThatIsNotA2p2s(t *testing.T) {
	for _, name := range Names {
		o, r := setup(t)
		kept := userEntry(t, name, o)
		if _, ok := adapters[name]; !ok {
			writeFile(t, hookPath(name, o), `{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"/opt/a2p2 hook --harness `+name+` --event UserPromptSubmit"}]}]}}`)
			if name == "agy" {
				writeFile(t, hookPath(name, o), `{"a2p2":{"PreInvocation":[{"type":"command","command":"/opt/a2p2 hook --harness agy --event PreInvocation"}]}}`)
			}
		}
		rep, err := Uninstall(name, o)
		if err != nil || !strings.Contains(rep, "kept the entry named a2p2") {
			t.Errorf("%s: %v %q", name, err, rep)
		}
		if !kept() || len(r.calls) != 0 {
			t.Errorf("%s: the person's entry is gone, or ran %q", name, r.calls)
		}
		if _, ok := adapters[name]; !ok && count(t, hookPath(name, o), name) != 0 {
			t.Errorf("%s: a2p2's own hook stays: %s", name, readString(t, hookPath(name, o)))
		}
	}
}

func TestHermesEditNeverTurnsAValidFileIntoAnInvalidOne(t *testing.T) {
	for _, c := range []struct {
		body string
		ok   bool
	}{
		{"mcp_servers:", true},
		{"model: x", true},
		{"mcp_servers: # note\n", true},
		{"mcp_servers: {} # empty\n", true},
		{"mcp_servers:\n", true},
		{"model:\r\n  default: x\r\nmcp_servers:\r\n  other:\r\n    command: o\r\n", true},
		{"model:\r\n  default: x\r\n", true},
		{"# only a comment", true},
		{"---\nmodel: x\n", true},
		{"mcp_servers:\n  other:\n    command: o\ndisplay:\n  skin: dark", true},
		{"", true},
		{"model:\r\n  a: 1\nb: 2\r\n", false},
		{"mcp_servers: {github: {command: npx}}\n", false},
		{"mcp_servers:\n\tgithub: x\n", false},
		{"- a\n- b\n", false},
		{"just a scalar\n", false},
		{"  indented: 1\n", false},
		{"a: 1\n---\nb: 2\n", false},
		{"mcp_servers: {}\n  x: 1\n", false},
		{"mcp_servers:\n  - a\n", false},
	} {
		o, _ := setup(t)
		p := adapterPath(t, "hermes", o)
		writeFile(t, p, c.body)
		_, err := Install("hermes", o)
		if (err == nil) != c.ok {
			t.Errorf("%q: err = %v", c.body, err)
			continue
		}
		b, _ := os.ReadFile(p)
		if !c.ok {
			if string(b) != c.body {
				t.Errorf("%q refused but changed: %q", c.body, b)
			}
			continue
		}
		y, err := parseHermes(b)
		if err != nil || y.entry < 0 {
			t.Errorf("%q: result does not parse back: %v\n%q", c.body, err, b)
			continue
		}
		if ok, cmd, _ := hermesFind(o); !ok || cmd != "/opt/a2p2" {
			t.Errorf("%q: entry %v %q in %q", c.body, ok, cmd, b)
		}
		if strings.Contains(c.body, "\r\n") && strings.Count(string(b), "\n") != strings.Count(string(b), "\r\n") {
			t.Errorf("%q: line endings not kept: %q", c.body, b)
		}
		orig, _ := parseHermes([]byte(c.body))
		if err := checkHermes(b, y.lines[y.entry:y.eod], orig.outside()); err != nil {
			t.Errorf("%q: %v\n%q", c.body, err, b)
		}
		if _, err := Uninstall("hermes", o); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(p); string(b) != c.body || (err != nil && c.body != "") {
			t.Errorf("%q: after uninstall %q %v", c.body, b, err)
		}
	}
}

func TestOpenCodeAndPiRefuseWhatTheyCannotEditExactly(t *testing.T) {
	for _, c := range []struct{ name, body string }{
		{"opencode", "[1, 2]\n"},
		{"opencode", "{\"mcp\": [1]}\n"},
		{"opencode", "{\"a\": 1} {\"b\": 2}\n"},
		{"pi", "---\nname: a2p2\n---\nmine\n"},
	} {
		o, r := setup(t)
		p := adapterPath(t, c.name, o)
		writeFile(t, p, c.body)
		before := tree(t, o.HomeDir)
		if _, err := Install(c.name, o); err == nil {
			t.Errorf("%s %q: accepted", c.name, c.body)
		}
		if !reflect.DeepEqual(tree(t, o.HomeDir), before) || len(r.calls) != 0 {
			t.Errorf("%s %q: changed the home", c.name, c.body)
		}
		if rec, _ := loadRecord(c.name, o); rec != nil {
			t.Errorf("%s %q: record saved for a refused install", c.name, c.body)
		}
	}
	o, _ := setup(t)
	jsonc, _ := opencodeFile(o, "opencode.jsonc")
	writeFile(t, jsonc, "{\n  // mine\n  \"mcp\": {\"a2p2\": {\"type\": \"remote\", \"url\": \"u\"},},\n}\n")
	if _, err := Install("opencode", o); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(jsonc); !strings.Contains(string(b), "// mine") {
		t.Errorf("the comment is gone: %s", b)
	}
}

func skipWithoutSymlinks(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "windows" {
		return
	}
	d := t.TempDir()
	if err := os.Symlink(filepath.Join(d, "x"), filepath.Join(d, "l")); err != nil {
		t.Skipf("this Windows account cannot make symbolic links: %v", err)
	}
}

func TestConfigSymlinksAreFollowedAndDanglingOnesRefused(t *testing.T) {
	skipWithoutSymlinks(t)
	for _, name := range Names {
		o, r := setup(t)
		p := hookPath(name, o)
		if _, ok := adapters[name]; ok {
			p = adapterPath(t, name, o)
		}
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), p); err != nil {
			t.Fatal(err)
		}
		before := tree(t, o.HomeDir)
		if _, err := Install(name, o); err == nil || !strings.Contains(err.Error(), "symlink to a missing file") {
			t.Errorf("%s: dangling link: err = %v", name, err)
		}
		if !reflect.DeepEqual(tree(t, o.HomeDir), before) || len(r.calls) != 0 {
			t.Errorf("%s: dangling link: wrote or ran %q", name, r.calls)
		}

		o2, _ := setup(t)
		o2.Run = fakeCLI(o2.HomeDir)
		p2 := strings.Replace(p, o.HomeDir, o2.HomeDir, 1)
		target := filepath.Join(t.TempDir(), "dotfiles", "conf")
		body := map[string]string{"hermes": "model:\n  default: x\n"}[name]
		if body == "" {
			body = `{"theme":"dark"}`
		}
		writeFile(t, target, body)
		os.MkdirAll(filepath.Dir(p2), 0o755)
		os.Symlink(target, p2)
		if _, err := Install(name, o2); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if st, err := os.Lstat(p2); err != nil || st.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s: link replaced", name)
		}
		if b, _ := os.ReadFile(target); !strings.Contains(string(b), "/opt/a2p2") {
			t.Fatalf("%s: target not written: %s", name, b)
		}
		if _, err := Uninstall(name, o2); err != nil {
			t.Fatal(err)
		}
		if st, err := os.Lstat(p2); err != nil || st.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s: link replaced by uninstall", name)
		}
	}

	o, _ := setup(t)
	cfg, _ := codexConfig(o)
	os.MkdirAll(filepath.Dir(cfg), 0o755)
	os.Symlink(filepath.Join(t.TempDir(), "missing"), cfg)
	if _, err := Install("codex", o); err == nil {
		t.Error("codex: dangling config.toml accepted")
	}
}
