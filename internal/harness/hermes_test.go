package harness

import (
	"os"
	"strings"
	"testing"
)

const hermesSeed = `# my settings
model:
  default: qwen3.6:64k   # local
  provider: custom
mcp_servers:
    github:
        command: npx
        args: ["-y", "server-github"]
    # a comment inside the block
display:
  skin: dark
`

func TestHermesInstallEditsOnlyItsEntryInConfigYAML(t *testing.T) {
	o, _ := setup(t)
	p := adapterPath(t, "hermes", o)
	writeFile(t, p, hermesSeed)
	if _, err := Install("hermes", o); err != nil {
		t.Fatal(err)
	}
	entry := "    a2p2:\n        command: \"/opt/a2p2\"\n        args: [\"mcp\", \"--harness\", \"hermes\"]\n"
	want := strings.Replace(hermesSeed, "mcp_servers:\n", "mcp_servers:\n"+entry, 1) + "plugins:\n  enabled: [a2p2]\n"
	if b, _ := os.ReadFile(p); string(b) != want {
		t.Fatalf("config.yaml:\n%s", b)
	}
	if ok, cmd, err := hermesFind(o); !ok || cmd != "/opt/a2p2" || err != nil {
		t.Fatalf("find: %v %q %v", ok, cmd, err)
	}

	stale := "model:\n  default: x\nmcp_servers:\n  a2p2:\n    command: /old/a2p2\n    args:\n    - mcp\n  github:\n    command: npx\n"
	writeFile(t, p, stale)
	if _, err := Install("hermes", o); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "/old/") || strings.Count(string(b), "a2p2:") != 1 || !strings.Contains(string(b), "  github:\n    command: npx\n") {
		t.Fatalf("stale entry:\n%s", b)
	}
	if _, err := Uninstall("hermes", o); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "model:\n  default: x\nmcp_servers:\n  github:\n    command: npx\n" {
		t.Fatalf("after uninstall:\n%s", b)
	}

	for body, ok := range map[string]bool{
		"model: {default: x}\n": true,
		"mcp_servers: {}\n":     true,
		"mcp_servers:\n":        true,
		"x: 1":                  true,
		"{model: x}\n":          false,
		"mcp_servers: {github: {command: npx}}\n":      false,
		"mcp_servers:\n\tgithub:\n\t\tcommand: npx\n":  false,
		"a: 1\n---\nb: 2\n":                            false,
		"mcp_servers:\n  x: 1\nmcp_servers:\n  y: 2\n": false,
		"mcp_servers:\n    x:\n      a: 1\n  y: 2\n":   false,
	} {
		o, _ := setup(t)
		p := adapterPath(t, "hermes", o)
		writeFile(t, p, body)
		_, err := Install("hermes", o)
		if (err == nil) != ok {
			t.Errorf("%q: err = %v", body, err)
			continue
		}
		if !ok {
			if b, _ := os.ReadFile(p); string(b) != body {
				t.Errorf("%q refused but modified: %s", body, b)
			}
			continue
		}
		if found, cmd, err := hermesFind(o); !found || cmd != "/opt/a2p2" || err != nil {
			b, _ := os.ReadFile(p)
			t.Errorf("%q: entry not found after install: %v %v\n%s", body, found, err, b)
		}
		if _, err := Uninstall("hermes", o); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(p); string(b) != body {
			t.Errorf("%q: not restored: %q", body, b)
		}
	}
}
