package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Foreign hooks in a layout no formatter would write: unsorted keys, mixed
// indentation, escapes, a large number and empty containers.
const oddHooks = `{
	"zeta": 9007199254740993,
  "model":"x\u005f<&>",
  "hooks" :  {
    "PreToolUse": [ {"matcher":"Bash","hooks":[{"command":"guard \u0041","type":"command"}]} ],
      "Stop": [
        {"hooks": [ { "type" : "command" , "command" : "my-wrapper hook --harness claude --event Stop" },
          {"type":"command","command":"/old/a2p2 hook --harness claude --event Stop","timeout":5} ]},
        {"hooks":[{"type":"command","command":"/old/a2p2 hook --harness claude --event Stop","timeout":5}]},
        { "hooks":[{"type":"command","command":"notify-send done"}] }
      ],
    "UserPromptSubmit":[{"hooks":[{"type":"command","command":"echo a2p2 hook"}]}]
  },
  "empty": {  }
}
`

func writeHooks(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readString(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInstallRemovesTheOldStopHookAndKeepsForeignBytes(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	p := hookPath("claude", o)
	writeHooks(t, p, oddHooks)
	rep, err := Install("claude", o)
	if err != nil {
		t.Fatal(err)
	}
	got := readString(t, p)
	if strings.Contains(got, "/old/a2p2") || !strings.Contains(rep, "Stop") {
		t.Fatalf("old Stop hooks stayed: %s\n%s", rep, got)
	}
	for _, keep := range []string{
		"{\n\t\"zeta\": 9007199254740993,\n  \"model\":\"x\\u005f<&>\",\n  \"hooks\" :  {\n",
		`"PreToolUse": [ {"matcher":"Bash","hooks":[{"command":"guard \u0041","type":"command"}]} ],`,
		`{"hooks": [ { "type" : "command" , "command" : "my-wrapper hook --harness claude --event Stop" }`,
		`{ "hooks":[{"type":"command","command":"notify-send done"}] }`,
		`{"hooks":[{"type":"command","command":"echo a2p2 hook"}]}`,
		"  },\n  \"empty\": {  }\n}\n",
	} {
		if !strings.Contains(got, keep) {
			t.Errorf("foreign bytes changed, want %q in:\n%s", keep, got)
		}
	}
}

func TestInstallThenUninstallChangesNoForeignByte(t *testing.T) {
	t.Parallel()
	const agy = "{\r\n\t\"other\" : {\"a\":[1,2.50]},\r\n\t\"PreInvocation\": [\r\n\t\t{\"type\":\"command\",\"command\":\"mine\"}\r\n\t]\r\n}"
	claude := strings.ReplaceAll(strings.ReplaceAll(oddHooks, "/old/a2p2", "/old/tool"), "\n\n", "\n")
	for name, body := range map[string]string{"claude": claude, "codex": claude, "agy": agy, "one line": `{"b":1,"hooks":{"X":[]},"a":"é"}`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := name
			if h == "one line" {
				h = "claude"
			}
			o, _ := setup(t)
			p := hookPath(h, o)
			writeHooks(t, p, body)
			if _, err := Install(h, o); err != nil {
				t.Fatal(err)
			}
			// A later foreign edit, so that uninstall cannot just restore its backup.
			later := func(s string) string { return strings.Replace(s, "{", `{"later":  true,`, 1) }
			writeHooks(t, p, later(readString(t, p)))
			if _, err := Uninstall(h, o); err != nil {
				t.Fatal(err)
			}
			if got, want := readString(t, p), later(body); got != want {
				t.Fatalf("got:\n%q\nwant:\n%q", got, want)
			}
		})
	}
}

func TestOpenCodeEditsKeepForeignBytes(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	p := filepath.Join(o.HomeDir, ".config", "opencode", "opencode.json")
	const body = "{\n\t\"theme\":\"x\",\n  \"mcp\" : { \"other\": {\"type\":\"local\",\"command\":[ \"o\" ]} }\n}\n"
	writeHooks(t, p, body)
	if _, err := Install("opencode", o); err != nil {
		t.Fatal(err)
	}
	later := func(s string) string { return strings.Replace(s, "{", `{"later":  true,`, 1) }
	writeHooks(t, p, later(readString(t, p)))
	if _, err := Uninstall("opencode", o); err != nil {
		t.Fatal(err)
	}
	if got, want := readString(t, p), later(body); got != want {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestHermesEditsKeepCommentsAndForeignBytes(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		path []string
		body string
	}{
		"hermes": {[]string{".hermes", "config.yaml"}, "# mine\nmodel:   x   # why\n\nmcp_servers:\n    other:\n        command: \"o\"   # keep\n\n# end\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o, _ := setup(t)
			p := filepath.Join(append([]string{o.HomeDir}, c.path...)...)
			writeHooks(t, p, c.body)
			if _, err := Install(name, o); err != nil {
				t.Fatal(err)
			}
			later := func(s string) string { return "# later\n" + s }
			writeHooks(t, p, later(readString(t, p)))
			if _, err := Uninstall(name, o); err != nil {
				t.Fatal(err)
			}
			if got, want := readString(t, p), later(c.body); got != want {
				t.Fatalf("got:\n%q\nwant:\n%q", got, want)
			}
		})
	}
}

func TestInstallRefusesABinaryNotNamedA2P2(t *testing.T) {
	t.Parallel()
	for _, name := range hookNames {
		o, r := setup(t)
		o.Binary = "/opt/a2p2_linux_amd64"
		for _, dry := range []bool{false, true} {
			o.DryRun = dry
			_, err := Install(name, o)
			if err == nil || !strings.Contains(err.Error(), "named a2p2") {
				t.Fatalf("%s: %v", name, err)
			}
		}
		for _, dir := range []string{o.HomeDir, o.StateDir} {
			if e, _ := os.ReadDir(dir); len(e) != 0 {
				t.Fatalf("%s: wrote %v", name, e)
			}
		}
		if len(r.calls) != 0 {
			t.Fatalf("%s: ran %v", name, r.calls)
		}
	}
}

func TestInstallRemovesAntigravitysOldStopHook(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	p := hookPath("agy", o)
	const mine = `{"type":"command","command":"mine"}`
	writeHooks(t, p, `{"Stop":[{"type":"command","command":"/old/a2p2 hook --harness agy --event Stop","timeout":5},`+mine+`],"other":"Stop"}`)
	if _, err := Install("agy", o); err != nil {
		t.Fatal(err)
	}
	if got := readString(t, p); strings.Contains(got, "/old/a2p2") || !strings.HasPrefix(got, `{"Stop":[`+mine+`],"other":"Stop",`) {
		t.Fatal(got)
	}
}
