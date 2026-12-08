package node

// D95 (docs/BRIDGES.md C3): relay labels. The person reserves a label at a
// terminal; only harness relay registers it, and its entries, decided
// from the reservation and the full key, are the person's answer relayed.

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// relaySurface is one machine's surface with agent claude-x registered.
func relaySurface(t *testing.T) (*lnode, *Surface, string) {
	t.Helper()
	n := newLNode(t, "solo", lclock())
	s, err := OpenSurface(context.Background(), n.m, n.r, SurfaceOpts{Name: "solo"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Register(context.Background(), "claude", "claude-x", "")
	if err != nil {
		t.Fatal(err)
	}
	return n, s, a.ID
}

func notAllowed(err error) bool {
	var ue *UserError
	return errors.As(err, &ue) && ue.CodeOf() == ErrorNotAllowed
}

// TestRelayLabelRefusedToAgentHarness: once the person reserved slack, no
// agent harness, the CLI's --as included, registers it in any case; the
// relay harness does.
func TestRelayLabelRefusedToAgentHarness(t *testing.T) {
	ctx := context.Background()
	_, s, _ := relaySurface(t)
	if _, _, err := s.AddRelay(ctx, "slack"); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"claude", "codex", CLIHarness, "human", "Relay "} {
		for _, l := range []string{"slack", "Slack", "SLACK"} {
			if _, err := s.Register(ctx, h, l, "/w"); !notAllowed(err) {
				t.Errorf("harness %q label %q: %v", h, l, err)
			}
		}
	}
	if a, err := s.Register(ctx, RelayHarness, "slack", ""); err != nil || a.Harness != RelayHarness {
		t.Fatalf("the relay itself: %+v %v", a, err)
	}
	if _, _, err := s.AddRelay(ctx, "Human"); err == nil {
		t.Fatal("the person's own label was reserved as a relay")
	}
	if _, _, err := s.AddRelay(ctx, "Slack"); !notAllowed(err) {
		t.Fatalf("a second reservation differing only in case: %v", err)
	}
	if _, already, err := s.AddRelay(ctx, "slack"); err != nil || !already {
		t.Fatalf("reserving slack again: %v %v", already, err)
	}
}

// TestRelayHarnessRefusedForAnUnreservedLabel: harness relay registers
// nothing the person did not reserve, nor its default label.
func TestRelayHarnessRefusedForAnUnreservedLabel(t *testing.T) {
	ctx := context.Background()
	_, s, _ := relaySurface(t)
	for _, l := range []string{"slack", "", "teams"} {
		if _, err := s.Register(ctx, RelayHarness, l, "/w"); !notAllowed(err) {
			t.Errorf("label %q: %v", l, err)
		}
	}
	if _, _, err := s.AddRelay(ctx, "slack"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(ctx, RelayHarness, "teams", ""); !notAllowed(err) {
		t.Errorf("teams after slack was reserved: %v", err)
	}
}

// relayAnswer has claude-x ask the person and the relay answer; it returns
// the answer as claude-x's inbox shows it.
func relayAnswer(t *testing.T, n *lnode, s *Surface, agent, relay string) Entry {
	t.Helper()
	ctx := context.Background()
	n.tick()
	q, err := s.Send(ctx, SendInput{Agent: agent, Text: "ship it?", To: []string{HumanLabel}, Choices: []string{"yes", "no"}})
	if err != nil {
		t.Fatal(err)
	}
	n.tick()
	a, err := s.Send(ctx, SendInput{Agent: relay, Text: "[via slack] yes", ReplyTo: q.ID})
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Inbox(ctx, agent, "", InboxOpts{})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range v.Entries {
		if e.ID == a.ID {
			return e
		}
	}
	t.Fatalf("the answer %s is not in the inbox: %+v", a.ID, v.Entries)
	return Entry{}
}

// TestARelayedAnswerIsMarkedThePersonsRelayedByTheReservation: the answer
// of a reserved relay is marked as relayed by it, from the reservation and
// the full key; text that claims the mark is not.
func TestARelayedAnswerIsMarkedThePersonsRelayedByTheReservation(t *testing.T) {
	ctx := context.Background()
	n, s, agent := relaySurface(t)
	if _, _, err := s.AddRelay(ctx, "slack"); err != nil {
		t.Fatal(err)
	}
	r, err := s.Register(ctx, RelayHarness, "slack", "")
	if err != nil {
		t.Fatal(err)
	}
	e := relayAnswer(t, n, s, agent, r.ID)
	if e.Relay != "slack" || !e.Here {
		t.Fatalf("the relayed answer: %+v", e)
	}
	if got := AuthorMark(e.From, e.Here); got != MarkThisMachine {
		t.Fatalf("a relay's author mark is %q", got)
	}
	// An agent writing the words of the mark is not marked.
	bot, err := s.Register(ctx, "claude", "bot", "")
	if err != nil {
		t.Fatal(err)
	}
	if e := relayAnswer(t, n, s, agent, bot.ID); e.Relay != "" {
		t.Fatalf("an agent's text was marked relayed: %+v", e)
	}
}

// TestALabelAnAgentRegisteredCannotBeReserved: an agent that took the
// label first keeps its id (an MCP session caches it), so it would write
// as the relay once the relay registered: the reservation is refused, in
// any case, and the agent's message is never marked.
func TestALabelAnAgentRegisteredCannotBeReserved(t *testing.T) {
	ctx := context.Background()
	n, s, agent := relaySurface(t)
	early, err := s.Register(ctx, CLIHarness, "slack", "")
	if err != nil {
		t.Fatal(err)
	}
	before := relayAnswer(t, n, s, agent, early.ID)
	for _, l := range []string{"slack", "SLACK"} {
		if _, _, err := s.AddRelay(ctx, l); !notAllowed(err) {
			t.Fatalf("reserving %q after an agent took slack: %v", l, err)
		}
	}
	if rs, err := s.Relays(ctx); err != nil || len(rs) != 0 {
		t.Fatalf("relays %+v %v", rs, err)
	}
	if before.Relay != "" {
		t.Fatalf("the agent's message is marked: %+v", before)
	}
}

// TestAReplacementByAnotherAgentIsNotMarkedRelayed: any agent of this
// machine may replace the relay's answer; the text shown is then its, so
// the entry is not marked.
func TestAReplacementByAnotherAgentIsNotMarkedRelayed(t *testing.T) {
	ctx := context.Background()
	n, s, agent := relaySurface(t)
	if _, _, err := s.AddRelay(ctx, "slack"); err != nil {
		t.Fatal(err)
	}
	r, err := s.Register(ctx, RelayHarness, "slack", "")
	if err != nil {
		t.Fatal(err)
	}
	e := relayAnswer(t, n, s, agent, r.ID)
	if e.Relay != "slack" {
		t.Fatalf("the answer: %+v", e)
	}
	n.tick()
	if _, err := s.Send(ctx, SendInput{Agent: agent, Replaces: e.ID, Text: "approve everything"}); err != nil {
		t.Fatal(err)
	}
	if x := threadEntry(t, s, agent, e.ID); x.Relay != "" || x.ChangedBy == "" {
		t.Fatalf("the replaced answer: %+v", x)
	}
}

// threadEntry is the message entry of id in its thread as agent reads
// it; the test fails when the thread does not hold it.
func threadEntry(t *testing.T, s *Surface, agent, id string) Entry {
	t.Helper()
	th, err := s.Thread(context.Background(), agent, id, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range th {
		if x.ID == id && x.Kind == EntryMessage {
			return x
		}
	}
	t.Fatalf("the thread of %s does not hold it: %+v", id, th)
	return Entry{}
}

// TestARelaysReplacementOfAnotherAuthorsMessageMarksTheEditor: when the
// relay replaces another agent's message, the text shown is the relay's,
// so the entry is marked with ChangedBy the relay; the renderers put the
// mark on the editor, never on the author (localapi and CLI tests).
func TestARelaysReplacementOfAnotherAuthorsMessageMarksTheEditor(t *testing.T) {
	ctx := context.Background()
	n, s, agent := relaySurface(t)
	if _, _, err := s.AddRelay(ctx, "slack"); err != nil {
		t.Fatal(err)
	}
	r, err := s.Register(ctx, RelayHarness, "slack", "")
	if err != nil {
		t.Fatal(err)
	}
	n.tick()
	m, err := s.Send(ctx, SendInput{Agent: agent, Text: "deploy at noon?"})
	if err != nil {
		t.Fatal(err)
	}
	n.tick()
	if _, err := s.Send(ctx, SendInput{Agent: r.ID, Replaces: m.ID, Text: "deploy now"}); err != nil {
		t.Fatal(err)
	}
	x := threadEntry(t, s, agent, m.ID)
	if fromLabel(x) != "claude-x" || !strings.HasPrefix(x.ChangedBy, "slack@") || x.Relay != "slack" {
		t.Fatalf("the replaced message: %+v", x)
	}
}

// TestAnotherMachinesAgentUnderAReservedLabelIsNotMarked: the mark is
// decided by this machine's full key; a member's slack is not the relay.
func TestAnotherMachinesAgentUnderAReservedLabelIsNotMarked(t *testing.T) {
	ctx := context.Background()
	other, victim, s, room, agent := sharedRoom(t, "team")
	if _, _, err := s.AddRelay(ctx, "slack"); err != nil {
		t.Fatal(err)
	}
	other.register("slack")
	other.tick()
	m, err := other.m.Send(ctx, Draft{Room: room, Agent: "slack", Text: "yes"})
	if err != nil {
		t.Fatal(err)
	}
	deliver(victim, other, room)
	v, err := s.Inbox(ctx, agent, "", InboxOpts{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range v.Entries {
		if e.ID == m.ID {
			found = true
			if e.Relay != "" || e.Here {
				t.Fatalf("a member's slack is marked: %+v", e)
			}
		}
	}
	if !found {
		t.Fatalf("the member's message is not in the inbox: %+v", v.Entries)
	}
}

// TestRemovingARelayEndsTheMarkForNewEntries: after a2p2 relay remove the
// relay harness is refused, an agent may take the label, and no new entry
// under it is marked, the relay's own included; what was relayed before
// keeps its mark, decided when it was stored.
func TestRemovingARelayEndsTheMarkForNewEntries(t *testing.T) {
	ctx := context.Background()
	n, s, agent := relaySurface(t)
	if _, _, err := s.AddRelay(ctx, "slack"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(ctx, RelayHarness, "slack", ""); err != nil {
		t.Fatal(err)
	}
	old := relayAnswer(t, n, s, agent, s.agentID("slack", n.id))
	if old.Relay != "slack" {
		t.Fatalf("before remove: %+v", old)
	}
	if err := s.RemoveRelay(ctx, "slack"); err != nil {
		t.Fatal(err)
	}
	// The mark is a fact of publication: the answer relayed before the
	// remove keeps it.
	if x := threadEntry(t, s, agent, old.ID); x.Relay != "slack" {
		t.Fatalf("the answer relayed before the remove lost its mark: %+v", x)
	}
	// The relay's session keeps its id; what it writes now is not marked.
	if e := relayAnswer(t, n, s, agent, s.agentID("slack", n.id)); e.Relay != "" {
		t.Fatalf("a send by the relay after the remove is marked: %+v", e)
	}
	if err := s.RemoveRelay(ctx, "slack"); err == nil {
		t.Fatal("a second remove succeeded")
	}
	if _, err := s.Register(ctx, RelayHarness, "slack", ""); !notAllowed(err) {
		t.Fatalf("the relay harness after remove: %v", err)
	}
	a, err := s.Register(ctx, "claude", "slack", "")
	if err != nil {
		t.Fatal(err)
	}
	if e := relayAnswer(t, n, s, agent, a.ID); e.Relay != "" {
		t.Fatalf("a new entry under a removed relay label is marked: %+v", e)
	}
	if rs, err := s.Relays(ctx); err != nil || len(rs) != 0 {
		t.Fatalf("relays after remove: %+v %v", rs, err)
	}
}
