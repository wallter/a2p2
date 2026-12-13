package node

// Found by the tenth hunt: the names a send gives are bounded before any
// is looked up (maxGivenTo, twice the agents a message may name), and a
// send over that bound was refused as if it named more than 32 agents.
// The bound stays -- it keeps a send's lookups small -- and the refusal
// now says what was exceeded.

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

func TestTooManyNamesForTheAddresseesSaysSo(t *testing.T) {
	e := newSurf(t)
	ctx := context.Background()
	// 32 agents -- the limit -- each named by its bare label and its full
	// id: 64 names, 32 agents, each counted once however it was written.
	var to []string
	for i := range core.MaxTo {
		a := fmt.Sprintf("a%02d", i)
		e.agent(a) // registered here, so the bare label resolves
		to = append(to, a, a+"@"+e.s.m.ID)
	}
	s, err := e.s.Send(ctx, SendInput{Agent: e.agent("me"), Text: "hi", To: to})
	if err != nil || len(s.To) != core.MaxTo {
		t.Fatalf("32 agents in two spellings each: %v (%d addressed)", err, len(s.To))
	}
	// The same 32 agents, one of them written a third way: still 32 agents,
	// each counted once however it was written. The limit is on the agents.
	to = append(to, "a00@"+short(e.s.m.ID))
	// The names are bounded before any is looked up (maxGivenTo); the
	// refusal says that, not that the agents are over the limit.
	if _, err := e.s.Send(ctx, SendInput{Agent: e.agent("me"), Text: "hi", To: to}); err == nil ||
		!strings.Contains(err.Error(), "at most 64 names; write each agent once") {
		t.Fatalf("32 agents, one written three ways (%d names): %v", len(to), err)
	}
}
