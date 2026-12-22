package harness

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestTheHookOfAFolderThatTwoSessionsShareWithoutNamesNamesNoMailboxAsYours(t *testing.T) {
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv("A2P2_NAME", "")
	m := surfacetest.NewMarked(t)
	hook := func(name, event, label string) string {
		t.Helper()
		var out bytes.Buffer
		if err := HookWith(t.Context(), m.Here.C, name, event, label, daemon.WakeAlways, strings.NewReader(`{"cwd":"/w/shared"}`), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	const notice = "[a2p2] Several agents use this folder. Unread: two-%[1]s (1). Start a session with A2P2_NAME=LABEL set for a notice of its own."
	shapes := map[string]string{
		"claude": `{"hookSpecificOutput":{"additionalContext":"` + notice + `","hookEventName":"UserPromptSubmit"}}`,
		"codex":  `{"hookSpecificOutput":{"additionalContext":"` + notice + `","hookEventName":"UserPromptSubmit"}}`,
		"agy":    `{"injectSteps":[{"systemMessage":{"systemMessage":"` + notice + `"}}]}`,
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
		for range 2 { // the first look marked nothing
			if got := hook(name, first, ""); got != want {
				t.Errorf("%s: %s\nwant %s", name, got, want)
			}
		}
		if got := hook(name, first, "two-"+name); !strings.Contains(got, "1 unread message (for you)") {
			t.Errorf("%s with a name: %s", name, got)
		}
		if got := hook(name, first, "one-"+name); got != "" {
			t.Errorf("%s with the other name: %s", name, got)
		}
		if got := hook(name, "Stop", ""); got != "" {
			t.Errorf("%s ends no turn for it: %s", name, got)
		}
	}
	if got := hook("claude", WakeEvent, "two-claude"); !strings.HasPrefix(got, "two-claude@") {
		t.Errorf("the wake hook of a named session waits for %q", got)
	}
	if got := hook("claude", WakeEvent, ""); got != "" {
		t.Errorf("the wake hook waits for %q", got)
	}
}

func TestTheNoticeOfSeveralAgentsHoldsOnlyFiveCleanLabelsAndCounts(t *testing.T) {
	t.Parallel()
	var as []localapi.AgentCount
	for i := range 7 {
		as = append(as, localapi.AgentCount{Agent: fmt.Sprintf("a%d\n<b>@11111111", i), Count: i + 1})
	}
	as = append(as, localapi.AgentCount{Agent: "\u202e@11111111", Count: 9})
	want := "[a2p2] Several agents use this folder. Unread: a0b (1), a1b (2), a2b (3), a3b (4), a4b (5) +2 more. " +
		"Start a session with A2P2_NAME=LABEL set for a notice of its own."
	if got := severalNotice(as); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}
