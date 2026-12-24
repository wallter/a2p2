package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/surfacetest"
)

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

// ownHooks is how many hooks install writes: Claude Code also gets the wake hook.
func ownHooks(name string) int { return 1 + len(specs[name].wake) }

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

func TestInstallFresh(t *testing.T) {
	for _, name := range hookNames {
		o, r := setup(t)
		rep, err := Install(name, o)
		if err != nil {
			t.Fatal(err)
		}
		if name == "codex" && !strings.Contains(rep, "/hooks") {
			t.Errorf("codex report lacks trust note: %s", rep)
		}
		if len(r.calls) != 2 || r.calls[0] != removeCall(name) || !strings.Contains(r.calls[1], "-- /opt/a2p2 mcp --harness "+name) {
			t.Errorf("%s calls = %q", name, r.calls)
		}
		if name == "claude" && !strings.Contains(r.calls[1], "--transport stdio --scope user") {
			t.Errorf("claude flags: %q", r.calls[1])
		}
		p := hookPath(name, o)
		if count(t, p, name) != ownHooks(name) {
			t.Errorf("%s: want %d entries", name, ownHooks(name))
		}
		var want any
		cmd := `/opt/a2p2 hook --harness ` + name + ` --event `
		switch name {
		case "agy":
			want = map[string]any{"a2p2": map[string]any{"PreInvocation": []any{map[string]any{"type": "command", "command": cmd + "PreInvocation", "timeout": 5.0}},
				"Stop": []any{map[string]any{"type": "command", "command": cmd + StoppedEvent, "timeout": 5.0}}}}
		default:
			want = map[string]any{"UserPromptSubmit": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": cmd + "UserPromptSubmit", "timeout": 5.0}}}}}
			for _, event := range specs[name].wake {
				want.(map[string]any)[event] = []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": wakeExec + cmd + WakeEvent, "timeout": 604800.0, map[string]string{"claude": "asyncRewake", "codex": "async"}[name]: true}}}}
			}
			want = map[string]any{"hooks": want}
		}
		if got := readJSON(t, p); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v want %v", name, got, want)
		}
	}
}

func TestInstallIsNotSupportedOnWindows(t *testing.T) {
	old := goos
	goos = "windows"
	defer func() { goos = old }()
	for _, name := range Names {
		o, r := setup(t)
		before := tree(t, o.HomeDir)
		if _, err := Install(name, o); err == nil || !strings.Contains(err.Error(), "not supported on Windows") {
			t.Errorf("%s: %v", name, err)
		}
		if len(r.calls) != 0 {
			t.Errorf("%s: ran the harness CLI %v", name, r.calls)
		}
		if after := tree(t, o.HomeDir); !reflect.DeepEqual(after, before) {
			t.Errorf("%s: wrote something: %v", name, after)
		}
	}
}

func TestUninstallIsNotSupportedOnWindows(t *testing.T) {
	old := goos
	goos = "windows"
	defer func() { goos = old }()
	for _, name := range Names {
		o, r := setup(t)
		seed(t, name, o)
		before := tree(t, o.HomeDir)
		if _, err := Uninstall(name, o); err == nil || !strings.Contains(err.Error(), "not supported on Windows") {
			t.Errorf("%s: %v", name, err)
		}
		if len(r.calls) != 0 {
			t.Errorf("%s: ran the harness CLI %v", name, r.calls)
		}
		if after := tree(t, o.HomeDir); !reflect.DeepEqual(after, before) {
			t.Errorf("%s: wrote something: %v", name, after)
		}
	}
}

func TestDoctorIsNotSupportedOnWindows(t *testing.T) {
	old := goos
	goos = "windows"
	defer func() { goos = old }()
	o, _ := setup(t)
	checks := Doctor(o)
	if len(checks) != 1 {
		t.Fatalf("checks %v", checks)
	}
	c := checks[0]
	if !c.OK || !strings.Contains(c.Info, "not supported on Windows") {
		t.Errorf("the one line: %+v", c)
	}
}

func removeCall(name string) string {
	if name == "claude" {
		return "claude mcp remove --scope user a2p2"
	}
	return name + " mcp remove a2p2"
}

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

func TestUninstallFreshLeavesEmptyObject(t *testing.T) {
	o, _ := setup(t)
	p := hookPath("claude", o)
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte("{}\n"), 0o644)
	Install("claude", o)
	Uninstall("claude", o)
	if b, err := os.ReadFile(p); err != nil || string(b) != "{}\n" {
		t.Errorf("got %q %v", b, err)
	}
}

func TestInvalidJSONRefused(t *testing.T) {
	for _, name := range hookNames {
		o, r := setup(t)
		p := hookPath(name, o)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("{not json"), 0o644)
		if _, err := Install(name, o); err == nil || !strings.Contains(err.Error(), "not a valid JSON") {
			t.Errorf("%s: err = %v", name, err)
		}
		if b, _ := os.ReadFile(p); string(b) != "{not json" || len(r.calls) != 0 {
			t.Errorf("%s: modified or ran commands: %q %q", name, b, r.calls)
		}
		if _, err := os.Stat(p + ".a2p2.bak"); err == nil {
			t.Errorf("%s: backup created", name)
		}
	}
}

func TestDryRunAndMissingCLI(t *testing.T) {
	for _, name := range hookNames {
		o, r := setup(t)
		o.DryRun = true
		rep, err := Install(name, o)
		if err != nil || !strings.Contains(rep, "would") {
			t.Errorf("%s: %q %v", name, rep, err)
		}
		if _, err := os.Stat(hookPath(name, o)); err == nil || len(r.calls) != 0 {
			t.Errorf("%s: dry run wrote or ran: %q", name, r.calls)
		}
		o.DryRun = false
		o.LookPath = func(string) (string, error) { return "", errors.New("nope") }
		if _, err := Install(name, o); err == nil || !strings.Contains(err.Error(), "not on PATH") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestDoctor(t *testing.T) {
	o, _ := setup(t)
	o.LookPath = func(f string) (string, error) {
		if f != "claude" && f != "codex" {
			return "", errors.New("no")
		}
		return f, nil
	}
	o.Run = fakeCLI(o.HomeDir)
	cs := Doctor(o)

	if len(cs) != 2 || !cs[0].OK || !cs[1].OK || !strings.Contains(cs[0].Info, "a2p2 install claude") {
		t.Fatalf("before install: %+v", cs)
	}
	Install("claude", o)
	Install("codex", o)
	for _, c := range Doctor(o) {
		if !c.OK && c.Name != "codex wakes when idle" {
			t.Errorf("after install: %+v", c)
		}
	}
	o.Binary = "/new/a2p2"
	for _, c := range Doctor(o) {
		if strings.HasSuffix(c.Name, "wakes when idle") { // wakecheck_test.go
			continue
		}
		if c.Name == "codex tool approval" {
			continue
		}
		if c.OK || !strings.Contains(c.Info, "different") {
			t.Errorf("stale: %+v", c)
		}
	}
}

func TestDoctorSaysWhenAnInstalledHarnessIsNotOnPATH(t *testing.T) {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	if _, err := Install("opencode", o); err != nil {
		t.Fatal(err)
	}
	o.LookPath = func(string) (string, error) { return "", errors.New("no") }
	cs := Doctor(o)
	found := map[string]bool{}
	for _, c := range cs {
		if strings.HasPrefix(c.Name, "codex") {
			t.Errorf("codex never installed, but reported: %+v", c)
		}
		if (c.Name == "claude" || c.Name == "opencode") && !c.OK && c.Status == StatusNotChecked && strings.Contains(c.Info, "not on PATH") {
			found[c.Name] = true
		}
	}
	if !found["claude"] || !found["opencode"] {
		t.Fatalf("missing installed-but-missing checks: %+v", cs)
	}
}

func TestAnyConnectedIsFalseUntilAHarnessIsInstalled(t *testing.T) {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	o.LookPath = func(f string) (string, error) {
		if f != "claude" {
			return "", errors.New("no")
		}
		return f, nil
	}
	if AnyConnected(nil) || AnyConnected(Doctor(o)) {
		t.Fatalf("connected before install: %+v", Doctor(o))
	}
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	if !AnyConnected(Doctor(o)) {
		t.Fatalf("not connected after install: %+v", Doctor(o))
	}
	o.Binary = "/new/a2p2"
	if !AnyConnected(Doctor(o)) {
		t.Fatalf("a stale install counts as not connected: %+v", Doctor(o))
	}
}

func hookEnv(t *testing.T) (c *localapi.Client, send func(), unread func() int) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := node.NewMachine(st, core.DeriveKey(make([]byte, 32)), node.MachineOpts{})
	rooms, err := node.OpenRooms(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	s, err := node.OpenSurface(ctx, m, rooms, node.SurfaceOpts{Name: "solo"})
	if err != nil {
		t.Fatal(err)
	}
	hookNode = m.ID
	dir := surfacetest.TempDir(t, "a2p2")
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: localapi.Handler(s, localapi.Info{})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	var codex string
	for _, h := range hookNames {
		a, err := s.Register(ctx, h, h+"-proj", "/work/proj")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Levels(ctx, a.ID, "", store.LevelAll); err != nil {
			t.Fatal(err)
		}
		if h == "codex" {
			codex = a.ID
		}
	}
	other, err := s.Register(ctx, "other", "bob", "/elsewhere")
	if err != nil {
		t.Fatal(err)
	}
	send = func() {
		if _, err := s.Send(ctx, node.SendInput{Agent: other.ID, Text: "SECRET BODY"}); err != nil {
			t.Fatal(err)
		}
	}
	unread = func() int {
		v, err := s.Inbox(ctx, codex, "", node.InboxOpts{})
		if err != nil {
			t.Fatal(err)
		}
		return len(v.Entries)
	}
	return localapi.NewClient(sock), send, unread
}

var hookNode string

func Hook(ctx context.Context, c *localapi.Client, name, event string, stdin io.Reader, stdout io.Writer) error {
	return HookWith(ctx, c, name, event, "", "", stdin, stdout)
}

func TestHookOutputs(t *testing.T) {
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	c, send, unread := hookEnv(t)
	runs := 0
	run := func(name, event, in string) string {
		var out bytes.Buffer
		if strings.HasPrefix(in, `{"`) { // a session that has heard nothing yet
			runs++
			in = fmt.Sprintf(`{"session_id":"%d","conversationId":"%[1]d",`, runs) + in[1:]
		}
		if err := Hook(context.Background(), c, name, event, strings.NewReader(in), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	in := map[string]string{
		"claude": `{"cwd":"/work/proj/sub"}`,
		"codex":  `{"cwd":"/work/proj"}`,
		"agy":    `{"workspacePaths":["/work/proj"],"cwd":"/nope"}`,
	}
	for _, name := range hookNames {
		if got := run(name, "UserPromptSubmit", in[name]); got != "" {
			t.Fatalf("%s: idle mesh printed %q", name, got)
		}
	}
	send()
	send()
	for _, name := range hookNames {
		ev := map[string]string{"claude": "UserPromptSubmit", "codex": "UserPromptSubmit", "agy": "PreInvocation"}[name]
		got := run(name, ev, in[name])
		if strings.Contains(got, "SECRET BODY") || strings.Count(got, "\n") != 1 {
			t.Errorf("%s: bad output %q", name, got)
		}
		n := "[a2p2] 2 unread in room local for " + name + "-proj: call inbox"
		var v map[string]any
		if err := json.Unmarshal([]byte(got), &v); err != nil {
			t.Fatalf("%s: %v: %q", name, err, got)
		}
		var text string
		if name == "agy" {
			step := v["injectSteps"].([]any)[0].(map[string]any)
			text = step["systemMessage"].(map[string]any)["systemMessage"].(string)
		} else {
			hs := v["hookSpecificOutput"].(map[string]any)
			if len(v) != 1 || hs["hookEventName"] != "UserPromptSubmit" {
				t.Errorf("%s: shape %v", name, v)
			}
			text = hs["additionalContext"].(string)
		}
		if text != n {
			t.Errorf("%s: notice %q, want %q", name, text, n)
		}
		stop := run(name, "Stop", in[name])
		var sv map[string]any
		json.Unmarshal([]byte(stop), &sv)
		want := "block"
		if name == "agy" {
			want = "continue"
		}
		if len(sv) != 2 || sv["decision"] != want || !strings.HasPrefix(sv["reason"].(string), "[a2p2] 2 unread") {
			t.Errorf("%s: stop output %q", name, stop)
		}
	}

	if n := unread(); n != 2 {
		t.Fatalf("after the hooks ran, %d unread, want 2", n)
	}

	if got := run("claude", "Stop", `{"cwd":"/work/proj","stop_hook_active":true}`); got != "" {
		t.Errorf("loop guard: %q", got)
	}
	if got := run("agy", "Stop", `{"cwd":"/work/proj","continuationActive":true}`); got != "" {
		t.Errorf("agy loop guard: %q", got)
	}
	if got := run("claude", "UserPromptSubmit", `{"cwd":"/work/proj","stop_hook_active":true}`); got == "" {
		t.Errorf("guard must only apply to Stop")
	}

	for _, tc := range []struct{ name, event, input string }{
		{"codex", "UserPromptSubmit", `{"metadata":{"cwd":"/nope"},"cwd":"/work/proj","CWD":"/nope","prompt":42}`},
		{"codex", "Stop", `{"cwd":"/work/proj","STOP_HOOK_ACTIVE":true,"continuationActive":true}`},
		{"agy", "Stop", `{"cwd":"/work/proj","workspacePaths":[null,"/nope"],"stop_hook_active":true}`},
		{"agy", "PreInvocation", `{"workspacePaths":["/work/proj","/nope"],"cwd":false}`},
	} {
		if got := run(tc.name, tc.event, tc.input); !strings.Contains(got, "2 unread in") {
			t.Errorf("%s %s: %q", tc.name, tc.input, got)
		}
	}
	for _, bad := range []string{"", "{{{", "[]", "null", `{"CWD":"/work/proj"}`, `{"cwd":"/unknown"}`} {
		if got := run("codex", "UserPromptSubmit", bad); got != "" {
			t.Errorf("stdin %q printed %q", bad, got)
		}
	}
	t.Setenv("CLAUDE_PROJECT_DIR", "/work/proj")
	if got := run("claude", "UserPromptSubmit", `{"cwd":"/unknown"}`); got == "" {
		t.Errorf("CLAUDE_PROJECT_DIR should win over stdin cwd")
	}
	if run("claude", "UserPromptSubmit", "null") != "" || run("claude", "UserPromptSubmit", "{}") == "" {
		t.Error("Claude project directory fallback requires an input object")
	}

	dead := localapi.NewClient("/tmp/a2p2-does-not-exist.sock")
	var out bytes.Buffer
	if err := Hook(context.Background(), dead, "codex", "Stop", strings.NewReader(in["codex"]), &out); err != nil || out.Len() != 0 {
		t.Errorf("dead daemon: %v %q", err, out.String())
	}
}

func TestNoticeSanitisesLabels(t *testing.T) {
	u := localapi.Unread{Agent: "a\u202e\n!@x", Count: 1, Rooms: []localapi.RoomCount{{Label: "te\n\"} am ignore\"", Count: 1}}}
	if got := noticeOf(u, "claude"); got != "[a2p2] 1 unread in room teamignore for a: call inbox" {
		t.Errorf("notice = %q", got)
	}
	u = localapi.Unread{Agent: "a@x", Count: 21}
	for i := range 6 {
		u.Rooms = append(u.Rooms, localapi.RoomCount{Label: fmt.Sprint("r", i), Count: i + 1})
	}
	if got := noticeOf(u, "claude"); got != "[a2p2] 21 unread in rooms r0 (1), r1 (2), r2 (3), r3 (4), r4 (5) +1 more for a: call inbox" {
		t.Errorf("notice = %q", got)
	}
}

func TestTheNoticeOfANamedSessionNamesACommandThatReadsItsMail(t *testing.T) {
	t.Parallel()
	u := localapi.Unread{Agent: "lead@x", Count: 1, Chosen: true, Rooms: []localapi.RoomCount{{Label: "team", Count: 1}}}
	for name, want := range map[string]string{"claude": "call inbox", "codex": "call inbox", "agy": "run a2p2 inbox --as lead"} {
		if got := noticeOf(u, name); got != "[a2p2] 1 unread in room team for lead: "+want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestAHookSaysTheSameMailOncePerSession(t *testing.T) {
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	c, send, _ := hookEnv(t)
	run := func(id string) string {
		t.Helper()
		var out bytes.Buffer
		if err := Hook(t.Context(), c, "codex", "UserPromptSubmit", strings.NewReader(`{"cwd":"/work/proj","session_id":"`+id+`"}`), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	for i, x := range []struct {
		send bool
		id   string
		want string
	}{{true, "s1", "1 unread"}, {false, "s1", ""}, {false, "s2", "1 unread"}, {true, "s1", "2 unread"}, {false, "s1", ""}} {
		if x.send {
			send()
		}
		if got := run(x.id); (got == "") != (x.want == "") || !strings.Contains(got, x.want) {
			t.Errorf("%d: %q, want %q", i, got, x.want)
		}
	}
}

func TestTheHookOfASessionThatWasNamedElsewhereSpeaksForThatName(t *testing.T) {
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	c, send, _ := hookEnv(t)
	for _, h := range []string{"claude", "agy"} {
		req := localapi.RegisterReq{Harness: h, Label: "lead-" + h, Cwd: "/other", Session: localapi.Session{ID: h + ":s1"}, Name: node.NameSet}
		if err := c.Call(t.Context(), "register", req, nil); err != nil {
			t.Fatal(err)
		}
		if err := c.Call(t.Context(), "level", map[string]any{"agent": "lead-" + h + "@" + hookNode[:8], "level": "all"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	send()
	for h, event := range map[string]string{"claude": "UserPromptSubmit", "agy": "PreInvocation"} {
		var out bytes.Buffer
		in := `{"cwd":"/work/proj","session_id":"s1","conversationId":"s1"}`
		if err := Hook(t.Context(), c, h, event, strings.NewReader(in), &out); err != nil || !strings.Contains(out.String(), "for lead-"+h+":") {
			t.Errorf("%s: %v %q", h, err, out.String())
		}
	}
}

func TestTheSessionOfAShellIsKnownUnlessTwoHarnessesAreAroundIt(t *testing.T) {
	for _, v := range sessionVars {
		t.Setenv(v.id, "")
	}
	t.Setenv("CLAUDE_PID", "7")
	if got := SessionOf("claude", "", os.Getenv); got != (localapi.Session{}) {
		t.Errorf("no session: %+v", got)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "a")
	want := localapi.Session{ID: "claude:a", Process: "claude:7", Shared: true}
	if got := SessionOf("claude", "", os.Getenv); got != want {
		t.Errorf("%+v", got)
	}
	t.Setenv("CODEX_SESSION_ID", "b")
	for _, name := range []string{"claude", "codex", "opencode"} {
		if got := SessionOf(name, "", os.Getenv); got != (localapi.Session{}) {
			t.Errorf("%s inside another harness: %+v", name, got)
		}
	}
	if got := SessionOf("codex", "c", os.Getenv); got.ID != "codex:c" { // a hook is told
		t.Errorf("%+v", got)
	}
	if got := ServerSession("claude"); got.ID != "claude:a" || got.Process != fmt.Sprint("claude:", os.Getppid()) {
		t.Errorf("%+v", got)
	}
	if got := ServerSession("codex"); got != (localapi.Session{}) {
		t.Errorf("%+v", got)
	}
}

func TestHookCmdShellSafe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs the hook command with sh")
	}
	for _, dir := range []string{"plain", "with space", "$(touch x)", "back`touch x`tick", `dq"uote`, "sq'uote", `both"'$HOME`} {
		work := t.TempDir()
		d := filepath.Join(work, dir)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		bin := filepath.Join(d, "a2p2")
		os.WriteFile(bin, []byte("#!/bin/sh\necho ran \"$@\"\n"), 0o755)
		cmd := hookCmd("claude", "Stop", Options{Binary: bin})
		c := exec.Command("sh", "-c", cmd)
		c.Dir = t.TempDir()
		out, err := c.CombinedOutput()
		if err != nil || string(out) != "ran hook --harness claude --event Stop\n" {
			t.Fatalf("%q: %v %q", dir, err, out)
		}
		if ents, _ := os.ReadDir(c.Dir); len(ents) != 0 {
			t.Fatalf("%q: side effect %v", dir, ents)
		}
		if !isOurs("claude", cmd) {
			t.Errorf("%q: own command not recognised: %s", dir, cmd)
		}
	}
}

func TestOwnershipIsExact(t *testing.T) {
	for _, c := range []string{
		"my-wrapper hook --harness claude --event Stop",
		"echo a2p2 hook --harness claude --event Stop",
		"/opt/a2p2 hook --harness claude --event Stop; rm -rf x",
		"/opt/a2p2 hook --harness codex --event Stop",
	} {
		if isOurs("claude", c) {
			t.Errorf("claimed foreign command %q", c)
		}
	}
	for _, c := range []string{
		"/opt/a2p2 hook --harness claude --event Stop",
		`"/old path/a2p2" hook --harness claude --event UserPromptSubmit`,
		`'/it'\''s/a2p2' hook --harness claude --event Stop`,
	} {
		if !isOurs("claude", c) {
			t.Errorf("missed own command %q", c)
		}
	}
	o, _ := setup(t)
	p := hookPath("claude", o)

	body := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"my-wrapper hook --harness claude --event Stop"},{"type":"command","command":"/opt/a2p2 hook --harness claude --event Stop"}]}]}}`
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(body), 0o600)
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	if _, err := Uninstall("claude", o); err != nil {
		t.Fatal(err)
	}
	want := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"my-wrapper hook --harness claude --event Stop"}]}]}}`
	if !reflect.DeepEqual(readJSON(t, p), func() any { var v any; json.Unmarshal([]byte(want), &v); return v }()) {
		b, _ := os.ReadFile(p)
		t.Fatalf("the Stop hook an earlier a2p2 wrote was not removed as its own, or user hooks changed: %s", b)
	}
}

func TestWriteSymlinkAndMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("checks Unix file modes, which Windows does not have")
	}
	o, _ := setup(t)
	p := hookPath("claude", o)
	real := filepath.Join(t.TempDir(), "dotfiles", "settings.json")
	os.MkdirAll(filepath.Dir(real), 0o755)
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(real, []byte(`{"model":"x"}`), 0o640)
	if err := os.Symlink(real, p); err != nil {
		t.Fatal(err)
	}
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(p); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink replaced: %v %v", st, err)
	}
	st, _ := os.Stat(real)
	if st.Mode().Perm() != 0o640 || count(t, real, "claude") == 0 {
		t.Fatalf("target mode %v / not updated", st.Mode())
	}
	if _, err := os.Stat(real + ".a2p2.bak"); err != nil {
		t.Fatalf("backup not next to target: %v", err)
	}

	o2, _ := setup(t)
	if _, err := Install("codex", o2); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(hookPath("codex", o2)); st.Mode().Perm() != 0o600 {
		t.Fatalf("new file mode %v", st.Mode())
	}
}

func TestInstallReadsHookFileAfterCLI(t *testing.T) {
	o, _ := setup(t)
	p := hookPath("claude", o)
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(`{"a":1}`), 0o600)
	o.Run = func(name string, args ...string) error {
		if len(args) > 1 && args[1] == "add" {
			return os.WriteFile(p, []byte(`{"a":1,"fromCLI":true}`), 0o600)
		}
		return nil
	}
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); !strings.Contains(string(b), "fromCLI") {
		t.Fatalf("CLI write lost: %s", b)
	}
}

type blockAfter struct {
	n bool
}

func (b *blockAfter) Read(p []byte) (int, error) {
	if !b.n {
		b.n = true
		return copy(p, `{"cwd":"/work/proj"}`), nil
	}
	select {}
}

func TestHookStdinNotWaitingForEOF(t *testing.T) {
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	c, send, _ := hookEnv(t)
	send()
	var out bytes.Buffer
	done := make(chan struct{})
	go func() {
		Hook(context.Background(), c, "codex", "UserPromptSubmit", &blockAfter{}, &out)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("hook waited for EOF")
	}
	if !strings.Contains(out.String(), "unread") {
		t.Fatalf("no notice: %q", out.String())
	}
}

func TestHookStdinAbandonedOnCancel(t *testing.T) {
	c, _, _ := hookEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	var out bytes.Buffer
	done := make(chan struct{})
	go func() {
		Hook(ctx, c, "codex", "UserPromptSubmit", &blockAfter{n: true}, &out)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("hook ignored ctx")
	}
	if out.Len() != 0 {
		t.Fatalf("printed %q", out.String())
	}
}

func TestHookSendsItsSessionNameSoSessionsSharingADirectoryAreTold(t *testing.T) {
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	c, send, _ := hookEnv(t)
	send()
	run := func(name string) string {
		t.Setenv("A2P2_NAME", name)
		var out bytes.Buffer
		if err := Hook(context.Background(), c, "codex", "UserPromptSubmit", strings.NewReader(`{"cwd":"/work/proj"}`), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := run("codex-proj"); !strings.Contains(got, "unread") {
		t.Fatalf("own label: %q", got)
	}
	if got := run("someone-else"); got != "" {
		t.Fatalf("another session's label was shown a count: %q", got)
	}
}

func TestDoctorForCodexSaysTheHookIsInstalledAndMustBeApprovedInHooks(t *testing.T) {
	o, _ := setup(t)
	o.LookPath = func(f string) (string, error) {
		if f != "claude" && f != "codex" {
			return "", errors.New("no")
		}
		return f, nil
	}
	o.Run = fakeCLI(o.HomeDir)
	Install("claude", o)
	Install("codex", o)
	seen := map[string]string{}
	for _, c := range Doctor(o) {
		seen[c.Name] = c.Info
	}
	if got := seen["codex hook"]; !strings.Contains(got, "unread-notice hook installed in") || !strings.Contains(got, "approve both in /hooks") ||
		strings.Contains(got, "trusted") {
		t.Errorf("codex hook line: %q", got)
	}
	if got := seen["claude hook"]; strings.Contains(got, "/hooks") {
		t.Errorf("claude hook line: %q", got)
	}
}

func TestHookDoesNotEchoWatcherPrompt(t *testing.T) {
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	c, send, unread := hookEnv(t)
	send()
	checks := 0
	check := func(name, event, prompt string, wantNotice bool) {
		t.Helper()
		checks++
		var out bytes.Buffer
		field := "prompt"
		if name == "agy" && event == "PreInvocation" {
			field = "lastUserInput"
		}
		in, _ := json.Marshal(map[string]string{"cwd": "/work/proj", field: prompt,
			"session_id": fmt.Sprint(checks), "conversationId": fmt.Sprint(checks)})
		if err := Hook(context.Background(), c, name, event, bytes.NewReader(in), &out); err != nil {
			t.Fatal(err)
		}
		if (out.Len() > 0) != wantNotice {
			t.Fatalf("%s %s %q: %q", name, event, prompt, out.String())
		}
	}
	for name, spec := range specs {
		for _, prompt := range []string{WakePrompt, WakePrompt + "\n", WakePrompt + "\r\n"} {
			check(name, spec.first, prompt, false)
		}
		check(name, spec.first, WakePrompt+" and review this", true)
		check(name, "Stop", WakePrompt, true)
	}
	check("agy", "UserPromptSubmit", WakePrompt, false)
	check("claude", "PreInvocation", WakePrompt, true)
	check("codex", "", WakePrompt, true)
	if unread() != 1 {
		t.Fatal("hook consumed the message")
	}
}
