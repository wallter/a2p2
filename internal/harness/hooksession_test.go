package harness

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/surfacetest"
)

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
		session := SessionOf(h, "", func(key string) string {
			if key == sessionVars[h].id {
				return "s1"
			}
			return ""
		})
		req := localapi.RegisterReq{Harness: h, Label: "lead-" + h, Cwd: "/other", Shell: true, Session: session, NameSession: true}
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

func TestTheHookOfAFolderThatTwoSessionsShareWithoutNamesNamesNoMailboxAsYours(t *testing.T) {
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv("A2P2_NAME", "")
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli") // only an interactive Claude Code session is woken
	m := surfacetest.NewMarked(t)
	hook := func(name, event, label string) string {
		t.Helper()
		var out bytes.Buffer
		if err := hookWith(t.Context(), m.Here.C, name, event, label, "", strings.NewReader(`{"cwd":"/w/shared"}`), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	const notice = "[a2p2] Several agents use this folder. Unread for two-%[1]s (1)"
	const defaultHint = ". If you are one of them: a2p2 whoami --name NAME"
	const agyHint = ". Confirm your label with the MCP whoami tool. If your shell exposes ANTIGRAVITY_CONVERSATION_ID, run a2p2 whoami --name LABEL to name the shell and hook. Otherwise, use a2p2 inbox --as LABEL for your own mail."
	shapes := map[string]string{
		"claude": `{"hookSpecificOutput":{"additionalContext":"` + notice + defaultHint + `","hookEventName":"UserPromptSubmit"}}`,
		"codex":  `{"hookSpecificOutput":{"additionalContext":"` + notice + defaultHint + `","hookEventName":"UserPromptSubmit"}}`,
		"agy":    `{"injectSteps":[{"systemMessage":{"systemMessage":"` + notice + agyHint + `"}}]}`,
	}
	for name, shape := range shapes {
		var two string
		for _, label := range []string{"one-" + name, "two-" + name} {
			a, err := m.Here.S.Register(t.Context(), name, label, "/w/shared")
			if err != nil {
				t.Fatal(err)
			}
			// It made a call of its own, so a wake hook of one agent would wait.
			if err := m.Here.C.Call(t.Context(), "identity", localapi.IdentityReq{Agent: a.ID}, nil); err != nil {
				t.Fatal(err)
			}
			two = a.ID
		}
		first := specs[name].first
		if got := hook(name, first, ""); got != "" {
			t.Errorf("%s without mail: %s", name, got)
		}
		m.Here.Send(t, node.SendInput{Agent: m.Here.S.HumanID(), Text: "zq7 private words", To: []string{two}})
		want := fmt.Sprintf(shape, name) + "\n"
		if got := hook(name, first, ""); got != want {
			t.Errorf("%s: %s\nwant %s", name, got, want)
		}
		if got := hook(name, first, ""); got != "" {
			t.Errorf("%s says it again: %s", name, got)
		}
		if got := hook(name, first, "two-"+name); !strings.Contains(got, "1 unread in room local for two-") {
			t.Errorf("%s with a name: %s", name, got)
		}
		if got := hook(name, first, "one-"+name); got != "" {
			t.Errorf("%s with the other name: %s", name, got)
		}
	}
	if got := hook("claude", wakeEvent, "two-claude"); !strings.HasPrefix(got, "two-claude@") {
		t.Errorf("the wake hook of a named session waits for %q", got)
	}
	if got := hook("claude", wakeEvent, ""); got != "" {
		t.Errorf("the wake hook waits for %q", got)
	}
}

func TestTheNoticeOfSeveralAgentsHoldsOnlyFiveCleanLabelsAndCounts(t *testing.T) {
	t.Parallel()
	var as []localapi.AgentCount
	for i := range 7 {
		as = append(as, localapi.AgentCount{Agent: fmt.Sprintf("a%d\n<b>@11111111", i), Count: i + 1})
	}
	want := "[a2p2] Several agents use this folder. Unread for a0b (1), a1b (2), a2b (3), a3b (4), a4b (5) +2 more. " +
		"If you are one of them: a2p2 whoami --name NAME"
	if got := severalNotice(as, "claude"); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestACLICallAsAHarnessAgentKeepsItsHookWorking(t *testing.T) {
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	c, send, unread := hookEnv(t)
	send()
	hook := func(session string) string {
		var out bytes.Buffer
		if err := Hook(context.Background(), c, "codex", "UserPromptSubmit", strings.NewReader(`{"cwd":"/work/proj","session_id":"`+session+`"}`), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if !strings.Contains(hook("s1"), "1 unread in") {
		t.Fatal("hook before the CLI call")
	}
	var a store.Agent
	if err := c.Call(context.Background(), "register", localapi.RegisterReq{Harness: node.CLIHarness, Label: "codex-proj"}, &a); err != nil {
		t.Fatal(err)
	}

	if a.Harness != "codex" || a.Cwd != filepath.FromSlash("/work/proj") {
		t.Fatalf("the CLI registration replaced the harness's: %+v", a)
	}
	var in localapi.InboxResp
	if err := c.Call(context.Background(), "inbox", localapi.InboxReq{Agent: a.ID}, &in); err != nil || len(in.Entries) != 1 {
		t.Fatalf("peek: %+v %v", in, err)
	}
	if got := hook("s2"); !strings.Contains(got, "1 unread in") {
		t.Fatalf("after the CLI call the hook printed %q", got)
	}
	if unread() != 1 {
		t.Fatal("peeking marked something seen")
	}

	if err := c.Call(context.Background(), "register", localapi.RegisterReq{Harness: node.CLIHarness, Label: "solo"}, &a); err != nil ||
		a.Harness != node.CLIHarness {
		t.Fatalf("cli-only agent: %+v %v", a, err)
	}
}
