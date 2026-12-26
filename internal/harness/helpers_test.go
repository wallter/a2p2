package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/wallter/a2p2/internal/surfacetest"
)

func gone(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s is still there (%v)", p, err)
		}
	}
}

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

func TestMain(m *testing.M) {
	for _, v := range sessionVars { // the tests may run in a session
		_ = os.Unsetenv(v.id)
	}

	home, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2t")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.Setenv("A2P2_HOME", home); err != nil {
		_ = os.RemoveAll(home)
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	if err := os.RemoveAll(home); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(code)
}

type rec struct {
	calls []string
	fail  map[string]bool
}

func (r *rec) run(name string, args ...string) error {
	c := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, c)
	if r.fail[strings.Join(args[:2], " ")] {
		return errors.New("boom")
	}
	return nil
}

func setup(t *testing.T) (Options, *rec) {
	if runtime.GOOS == "windows" {
		t.Skip("harnesses are not supported on Windows (D114); the refusals set goos")
	}
	r := &rec{fail: map[string]bool{"mcp remove": true}}
	return Options{HomeDir: t.TempDir(), StateDir: filepath.Join(t.TempDir(), "installs"), Binary: "/opt/a2p2", Run: r.run,
		LookPath: func(f string) (string, error) { return "/bin/" + f, nil }}, r
}

func hookPath(name string, o Options) string {
	return filepath.Join(append([]string{o.HomeDir}, specs[name].file...)...)
}

func readJSON(t *testing.T, p string) any {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("%s: %v\n%s", p, err, b)
	}
	return v
}

func count(t *testing.T, p, name string) int {
	b, _ := os.ReadFile(p)
	return strings.Count(string(b), strings.TrimSpace(marker(name)))
}

// ownHooks is how many hooks install writes.
func ownHooks(name string) int { return len(hookEvents(specs[name])) }

func seed(t *testing.T, name string, o Options) string {

	body := `{"model":"x","n":1.50,"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo hi"}]}],"UserPromptSubmit":[{"hooks":[{"type":"command","command":"other"}]}]}}`
	if name == "agy" {
		body = `{"mine":{"PostToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"echo hi"}]}],"PreInvocation":[{"type":"command","command":"other"}]},"other":{}}`
	}
	p := hookPath(name, o)
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(body), 0o644)
	return body
}

func removeCall(name string) string {
	if name == "claude" {
		return "claude mcp remove --scope user a2p2"
	}
	return name + " mcp remove a2p2"
}

func fakeCLI(home string) func(string, ...string) error {
	created := map[string]bool{}
	mkdir := func(dir string) {
		var made []string
		for d := dir; d != home; d = filepath.Dir(d) {
			if _, err := os.Stat(d); err == nil {
				break
			}
			made = append(made, d)
		}
		os.MkdirAll(dir, 0o755)
		for _, d := range made {
			created[d] = true
		}
	}
	cleanup := func(path string, empty bool) {
		if !empty || !created[path] {
			return
		}
		os.Remove(path)
		delete(created, path)
		for d := filepath.Dir(path); created[d]; d = filepath.Dir(d) {
			if os.Remove(d) != nil {
				break
			}
			delete(created, d)
		}
	}
	return func(cli string, args ...string) error {
		path := filepath.Join(append([]string{home}, specs[cli].mcpFile...)...)
		add := len(args) >= 2 && args[1] == "add"
		var command string
		var cmdArgs []string
		if add {
			for i, a := range args {
				if a == "--" {
					command, cmdArgs = args[i+1], args[i+2:]
				}
			}
		}
		b, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) && add {
			mkdir(filepath.Dir(path))
			created[path] = true
		}
		if cli == "codex" {
			s := string(b)
			i := strings.Index(s, codexTable+"\n")
			if !add {
				if i < 0 {
					return errors.New("no such server")
				}
				j := strings.Index(s[i+len(codexTable):], "\n[")
				rest := ""
				if j >= 0 {
					rest = s[i+len(codexTable)+j+1:]
				}
				s = s[:i] + rest
				os.WriteFile(path, []byte(s), 0o600)
				cleanup(path, s == "")
				return nil
			}
			q, _ := json.Marshal(cmdArgs)
			s += fmt.Sprintf("%s\ncommand = %q\nargs = %s\n", codexTable, command, strings.ReplaceAll(string(q), ",", ", "))
			return os.WriteFile(path, []byte(s), 0o600)
		}
		doc := map[string]any{}
		if len(b) > 0 {
			if err := json.Unmarshal(b, &doc); err != nil {
				return err
			}
		}
		servers, _ := doc["mcpServers"].(map[string]any)
		if !add {
			if servers["a2p2"] == nil {
				return errors.New("no such server")
			}
			delete(servers, "a2p2")
			if len(servers) == 0 {
				delete(doc, "mcpServers")
			}
		} else {
			if servers == nil {
				servers = map[string]any{}
				doc["mcpServers"] = servers
			}
			servers["a2p2"] = map[string]any{"command": command, "args": cmdArgs}
		}
		out, _ := json.MarshalIndent(doc, "", "  ")
		os.WriteFile(path, out, 0o600)
		cleanup(path, len(doc) == 0)
		return nil
	}
}

func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		v := info.Mode().String()
		if info.Mode()&os.ModeSymlink != 0 {
			l, _ := os.Readlink(p)
			out[rel] = v + " -> " + l
			return nil
		}
		if !d.IsDir() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			v += " " + string(b)
		}
		out[rel] = v
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// lockedBuffer is a buffer that a test reads while the hook writes.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
