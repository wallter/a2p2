package node

// Relay labels (D95, docs/BRIDGES.md C3). The person reserves a label at a
// terminal as the relay of their answers from elsewhere, as a chat bridge
// relays a button tap. Only harness relay registers a reserved label, and
// harness relay registers only a reserved label; an agent's MCP server
// refuses that harness as it refuses human. An entry whose author is a
// reserved relay of this machine, by the full key, whose text no other
// agent replaced, is the person's answer relayed: the surfaces mark it, from
// the reservation, never from text. It stays information, never approval:
// nothing a relay sends confirms a request.

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// RelayHarness is the harness a reserved relay label registers with.
const RelayHarness = "relay"

// IsRelayHarness reports whether harness names the relay harness, in any
// case: an MCP server never registers with it.
func IsRelayHarness(harness string) bool {
	return strings.EqualFold(core.CleanLabel(harness), RelayHarness)
}

// relayLabel is label checked as a relay label: valid, and never the
// person's own.
func relayLabel(label string) (string, error) {
	l := core.CleanLabel(label)
	if !core.ValidLabel(l) {
		return "", userErr("bad relay label %q", label)
	}
	if IsPerson(l) {
		return "", userErr("the label %q is the person's own; a relay takes another label, such as slack", HumanLabel)
	}
	return l, nil
}

// AddRelay reserves label as the person's relay. The CLI calls it only at
// a terminal outside an agent's shell (a2p2 relay add); the daemon log
// records it. A label any agent registered with another harness is
// refused: that agent's session keeps the id, so it would write as the
// relay once the relay registers. already: it was reserved before.
func (s *Surface) AddRelay(ctx context.Context, label string) (r store.Relay, already bool, err error) {
	l, err := relayLabel(label)
	if err != nil {
		return store.Relay{}, false, err
	}
	r, added, err := s.m.st.AddRelay(ctx, l, RelayHarness, s.m.now())
	var taken *store.ErrRelayTaken
	switch {
	case errors.As(err, &taken) && taken.Harness != "":
		return store.Relay{}, false, codedErr(ErrorNotAllowed, "the label %q was registered here by an agent (harness %s), "+
			"which could keep writing under it: reserve another label, and give the bridge that label", l, taken.Harness)
	case errors.As(err, &taken):
		return store.Relay{}, false, codedErr(ErrorNotAllowed, "%q is already reserved as %q; a2p2 relay list shows them", l, taken.Other)
	case err != nil:
		return store.Relay{}, false, err
	}
	if added {
		slog.Warn("relay label reserved by the person (a2p2 relay add)", "label", l)
	}
	return r, !added, nil
}

// RemoveRelay ends the reservation of label: new entries under it are no
// longer marked, and any harness may register it again.
func (s *Surface) RemoveRelay(ctx context.Context, label string) error {
	l, err := relayLabel(label)
	if err != nil {
		return err
	}
	removed, err := s.m.st.RemoveRelay(ctx, l)
	if err != nil {
		return err
	}
	if !removed {
		return codedErr(ErrorNotFound, "%q is not a reserved relay label; a2p2 relay list shows them", l)
	}
	slog.Warn("relay label released by the person (a2p2 relay remove)", "label", l)
	return nil
}

// Relays lists the reserved relay labels.
func (s *Surface) Relays(ctx context.Context) ([]store.Relay, error) { return s.m.st.Relays(ctx) }

// relays is the set of reserved labels.
func (s *Surface) relays(ctx context.Context) (map[string]bool, error) {
	rs, err := s.m.st.Relays(ctx)
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	out := make(map[string]bool, len(rs))
	for _, r := range rs {
		out[r.Label] = true
	}
	return out, nil
}

// withRelays is x with the reserved labels, to mark entries: only entry
// rendering loads them, so a failure here never changes how ids are
// written elsewhere (AgentIDs).
func (s *Surface) withRelays(ctx context.Context, x idForms) (idForms, error) {
	var err error
	x.relays, err = s.relays(ctx)
	return x, err
}

// checkRelayRegister refuses a reserved label, in any case, to any harness
// but relay, and harness relay to a label not reserved.
func (s *Surface) checkRelayRegister(ctx context.Context, harness, label string) error {
	rs, err := s.relays(ctx)
	if err != nil {
		return err
	}
	reserved := ""
	for l := range rs {
		if strings.EqualFold(l, label) {
			reserved = l
		}
	}
	switch {
	case harness == RelayHarness && reserved != label:
		return codedErr(ErrorNotAllowed, "the harness relay registers only a label the person reserved at a terminal "+
			"(a2p2 relay add %s); %q is not reserved", label, label)
	case harness != RelayHarness && reserved != "":
		return codedErr(ErrorNotAllowed, "the label %q is reserved as the person's relay (a2p2 relay list); "+
			"only the relay registers it", reserved)
	}
	return nil
}

// checkRelaySender refuses a send under a reserved label from an agent
// that was not registered as the relay: one registered under the label
// before it was reserved keeps no way to write as the person's relay.
func (s *Surface) checkRelaySender(ctx context.Context, label string) error {
	rs, err := s.relays(ctx)
	if err != nil {
		return err
	}
	if _, ok := rs[label]; !ok {
		return nil
	}
	agents, err := s.m.st.Agents(ctx)
	if err != nil {
		return err
	}
	id := s.agentID(label, s.m.ID)
	for _, a := range agents {
		if a.ID == id && a.Harness == RelayHarness {
			return nil
		}
	}
	return codedErr(ErrorNotAllowed, "the label %q is reserved as the person's relay; only the relay sends under it", label)
}

// relayOf is the reserved relay label e's author is, or "": an author of
// this machine (by the full key) under a reserved label, whose text shown
// no other agent wrote (ChangedBy is empty: any agent of this machine can
// replace a message, and the replacement is its text, not the relay's).
func relayOf(rs map[string]bool, e Entry) string {
	if !e.Here || e.ChangedBy != "" || len(rs) == 0 {
		return ""
	}
	if l := fromLabel(e); rs[l] {
		return l
	}
	return ""
}

// RelayedWords are the words after a relayed entry's author, from its
// relay label: the person's answer relayed, information not approval.
func RelayedWords(relay string) string { return MarkThisPerson + ", relayed by " + relay }
