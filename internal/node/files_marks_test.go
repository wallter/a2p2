package node

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// TestTheSendWithFilesCardWritesSharedIDsInFullAndMarksEachAgent (D65,
// group H's open point): from a stored request to the card's text, the
// asking agent and an addressee of this machine are written with the
// full key when another known machine shares this machine's short id,
// and each carries the mark decided from the full key; an agent of
// another machine keeps its short id and no mark.
// Requirements: L1, P3
func TestTheSendWithFilesCardWritesSharedIDsInFullAndMarksEachAgent(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	twin := a.id[:8] + strings.Repeat("0", len(a.id)-8)
	if twin == a.id {
		twin = a.id[:8] + strings.Repeat("1", len(a.id)-8)
	}
	st := a.state(room)
	st.Members = append(st.Members, twin)
	a.r.setState(room, &st)

	p := writeSource(t, "build.log", "bytes")
	to := []core.Addressee{{Agent: "agent-b", Node: b.id}, {Agent: HumanLabel, Node: a.id}}
	if _, err := a.f.RequestSend(context.Background(), FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "see", To: to}, Files: []string{p}}); err != nil {
		t.Fatal(err)
	}
	vs, err := (&Surface{m: a.m, r: a.r}).Waiting(context.Background())
	if err != nil || len(vs) != 1 || vs[0].Send == nil {
		t.Fatalf("%+v %v", vs, err)
	}
	v := vs[0]
	for _, want := range []string{
		"by agent " + Isolate("alice@"+a.id) + " (" + MarkThisMachine + ")",
		Isolate("agent-b@"+short(b.id)) + ", ",
		Isolate("human@"+a.id) + " (" + MarkThisPerson + ")",
	} {
		if !strings.Contains(v.Text, want) {
			t.Errorf("card text %q lacks %q", v.Text, want)
		}
	}
	if strings.Contains(v.Text, Isolate("agent-b@"+short(b.id))+" (") {
		t.Errorf("an agent of another machine is marked: %q", v.Text)
	}
	if v.Send.Agent != "alice@"+a.id || len(v.Send.To) != 2 || v.Send.To[1] != "human@"+a.id || v.Send.To[0] != "agent-b@"+short(b.id) {
		t.Errorf("send view ids %q %q", v.Send.Agent, v.Send.To)
	}
}

// Ruling 5 review: the text of a send with files names agents by short
// id unless another known machine shares it, so a member joining between
// the check of the text shown and the decision can change it. A decline
// is decided under the lock that membership changes take, and an
// approval checks inside the transaction that publishes that the members
// its text was built from have not changed: made with the old text,
// either decides nothing, and the request stays waiting.
// Requirements: L1, P3
func TestASendWithFilesWhoseTextChangedAfterTheCheckIsNotDecided(t *testing.T) {
	ctx := context.Background()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	p := writeSource(t, "build.log", "bytes")
	to := []core.Addressee{{Agent: "agent-b", Node: b.id}}
	res, err := a.f.RequestSend(ctx, FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "see", To: to}, Files: []string{p}})
	if err != nil {
		t.Fatal(err)
	}
	s := &Surface{m: a.m, r: a.r}
	vs, err := s.Waiting(ctx)
	if err != nil || len(vs) != 1 {
		t.Fatalf("%+v %v", vs, err)
	}
	shown := vs[0].Text
	twin := b.id[:8] + strings.Repeat("0", len(b.id)-8)
	if twin == b.id {
		twin = b.id[:8] + strings.Repeat("1", len(b.id)-8)
	}
	for _, approve := range []bool{true, false} {
		testHook = func(point string) error {
			if point == "confirm:send" { // a machine sharing b's short id is now known
				st := a.state(room)
				if !slices.Contains(st.Members, twin) {
					st.Members = append(st.Members, twin)
					a.r.setState(room, &st)
				}
			}
			return nil
		}
		_, err := s.Confirm(ctx, res.Request, approve, false, vs[0].Send.Terms, shown)
		testHook = nil
		if err == nil || err.Error() != RequestChangedText {
			t.Fatalf("approve %v with the text before the join: %v", approve, err)
		}
		if q, err := a.st.GetRequest(ctx, res.Request); err != nil || q.State != store.RequestPending {
			t.Fatalf("approve %v: decided anyway: %+v %v", approve, q, err)
		}
		// as it was: the next attempt changes the text again
		a.r.mu.Lock()
		st := a.state(room)
		st.Members = slices.DeleteFunc(st.Members, func(m string) bool { return m == twin })
		a.r.setState(room, &st)
		a.r.mu.Unlock()
	}
}

// Ruling on review 2: an approval of a send with files while a prune is
// due (a read found expired text) completes, and publishes once: no lock
// the prune takes is held through the write. A decline likewise.
// Requirements: L1, P3
func TestASendWithFilesIsDecidedWhileAPruneIsDue(t *testing.T) {
	ctx := context.Background()
	for _, approve := range []bool{true, false} {
		ns := filesNet(t, "a", "b")
		a, b := ns[0], ns[1]
		room := fileRoom(t, a, b)
		p := writeSource(t, "build.log", "bytes")
		res, err := a.f.RequestSend(ctx, FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "see",
			To: []core.Addressee{{Agent: "agent-b", Node: b.id}}}, Files: []string{p}})
		if err != nil {
			t.Fatal(err)
		}
		s := &Surface{m: a.m, r: a.r}
		vs, err := s.Waiting(ctx)
		if err != nil || len(vs) != 1 {
			t.Fatalf("%+v %v", vs, err)
		}
		a.m.pruneDue.Store(true)
		done := make(chan error, 1)
		var c Confirmation
		go func() {
			var err error
			c, err = s.Confirm(ctx, res.Request, approve, false, vs[0].Send.Terms, vs[0].Text)
			done <- err
		}()
		select {
		case err := <-done:
			want := store.RequestDeclined
			if approve {
				want = store.RequestApproved
			}
			if err != nil || c.State != want {
				t.Fatalf("approve %v: %+v %v", approve, c, err)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("approve %v: the decision did not return while a prune was due", approve)
		}
	}
}

// Ruling on review 2: a send with files whose room is left between the
// check of the text shown and the decision is not decided: not_found,
// for an approval and a decline.
// Requirements: P3
func TestASendWithFilesWhoseRoomIsLeftDuringTheDecisionIsNotFound(t *testing.T) {
	ctx := context.Background()
	for _, approve := range []bool{true, false} {
		ns := filesNet(t, "a", "b")
		a, b := ns[0], ns[1]
		room := fileRoom(t, a, b)
		p := writeSource(t, "build.log", "bytes")
		res, err := a.f.RequestSend(ctx, FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "see",
			To: []core.Addressee{{Agent: "agent-b", Node: b.id}}}, Files: []string{p}})
		if err != nil {
			t.Fatal(err)
		}
		s := &Surface{m: a.m, r: a.r}
		vs, err := s.Waiting(ctx)
		if err != nil || len(vs) != 1 {
			t.Fatalf("%+v %v", vs, err)
		}
		point := "confirm:checked" // a decline takes mu after it
		if approve {
			point = "confirm:send"
		}
		testHook = func(at string) error {
			if at == point {
				if err := a.r.Leave(ctx, room); err != nil {
					t.Errorf("leave: %v", err)
				}
			}
			return nil
		}
		_, err = s.Confirm(ctx, res.Request, approve, false, vs[0].Send.Terms, vs[0].Text)
		testHook = nil
		var ue *UserError
		if !errors.As(err, &ue) || ue.Code != ErrorNotFound {
			t.Fatalf("approve %v after the room was left: %v", approve, err)
		}
	}
}
