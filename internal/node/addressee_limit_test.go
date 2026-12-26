package node

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

func TestTooManyNamesForTheAddresseesSaysSo(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := context.Background()

	var to []string
	for i := range core.MaxTo {
		a := fmt.Sprintf("a%02d", i)
		e.agent(a)
		to = append(to, a, a+"@"+e.s.m.ID)
	}
	s, err := e.s.Send(ctx, SendInput{Agent: e.agent("me"), Text: "hi", To: to})
	if err != nil || len(s.To) != core.MaxTo {
		t.Fatalf("32 agents in two spellings each: %v (%d addressed)", err, len(s.To))
	}

	to = append(to, "a00@"+short(e.s.m.ID))

	if _, err := e.s.Send(ctx, SendInput{Agent: e.agent("me"), Text: "hi", To: to}); err == nil ||
		!strings.Contains(err.Error(), "at most 64 names; write each agent once") {
		t.Fatalf("32 agents, one written three ways (%d names): %v", len(to), err)
	}
}
