package node

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestAResponseThatDoesNotFitItsRequestIsRefusedBeforeAnythingIsApplied(t *testing.T) {
	t.Parallel()
	cases := map[string]func(q *wire.PullRequest, r *wire.PullResponse){
		"page without detail asked": func(q *wire.PullRequest, r *wire.PullResponse) {
			if q.Detail == nil {
				r.Page = append(r.Page, json.RawMessage(`{}`))
			}
		},
		"detail without detail asked": func(q *wire.PullRequest, r *wire.PullResponse) {
			if q.Detail == nil {
				r.Detail = map[string][]wire.StreamDetail{}
			}
		},
		"a sum that is not the digests' sum": func(q *wire.PullRequest, r *wire.PullResponse) {
			if q.Sum != "" && !r.Same {
				r.Sum = strings.Repeat("0", 96)
			}
		},
		"a same with log entries": func(q *wire.PullRequest, r *wire.PullResponse) {
			if q.Sum != "" && !r.Same {
				r.Same, r.Authors, r.Digests, r.Sum = true, nil, nil, ""
				r.Log.Entries = append(r.Log.Entries, json.RawMessage(`{}`))
			}
		},
		"detail of an author not asked": func(q *wire.PullRequest, r *wire.PullResponse) {
			if q.Detail != nil {
				r.Detail[junkNode(1)] = []wire.StreamDetail{}
			}
		},
		"malformed detail": func(q *wire.PullRequest, r *wire.PullResponse) {
			for a, d := range r.Detail {
				if len(d) > 0 {
					d[0].X = d[0].C + 1
					r.Detail[a] = d
				}
			}
		},
		"too large": func(q *wire.PullRequest, r *wire.PullResponse) {
			if q.Detail != nil {
				r.Peers = nil
				r.Log.Extra = nil
				big := strings.Repeat("a", wire.MaxResponseBytes)
				r.Page = append(r.Page, json.RawMessage(`"`+big+`"`))
			}
		},
	}
	for name, tamper := range cases {
		t.Run(name, func(t *testing.T) {
			a, b, net, room := pairWithHistory(t)
			id := a.send(room, "alice", "x")
			var q *wire.PullRequest
			net.lose = func(_, _ string, req *wire.PullRequest, _ *wire.PullResponse) bool { q = req; return false }
			net.tamper = func(_, _ string, r *wire.PullResponse) { tamper(q, r) }
			if _, err := b.pullFrom(room, a, PullOpts{}); err == nil {
				t.Fatal("accepted")
			}
			if _, ok := b.held(room, id); ok {
				t.Fatal("something of it was applied")
			}
		})
	}
}

func TestKnownPositionsAreNotedOnlyForAdmittedAuthors(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	fake := junkNode(7)
	d := []wire.StreamDetail{{E: "0123456789abcdef", C: 9}}
	q := &wire.PullRequest{V: wire.PullVersion, Room: room, Snap: wire.Sum(map[string]string{fake: wire.Digest(d)}),
		Detail: map[string][]wire.StreamDetail{fake: d}}
	q.Log.Heads, q.Log.Extra = a.r.rooms[room].logHeads()
	if _, err := a.x.Serve(context.Background(), b.id, q); err != nil {
		t.Fatal(err)
	}
	if err := a.st.View(context.Background(), func(rd *store.Reader) error {
		ss, err := rd.Streams(room)
		for _, s := range ss {
			if s.Author == fake {
				t.Fatalf("a stream row for an author not admitted: %+v", s)
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRefusedRecordsAreNotStoredOnBothPaths(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	a.send(room, "alice", "x")
	b.send(room, "bob", "y")
	b.mustPull(room, a, PullOpts{})
	a.mustPull(room, b, PullOpts{})
	x2 := a.send(room, "alice", "x2")
	y2 := b.send(room, "bob", "y2")
	stripped := 0
	strip := func(ws []json.RawMessage) {
		stripped += len(ws)
		for i, w := range ws {
			var m map[string]any
			_ = json.Unmarshal(w, &m)

			sig := []byte(m["s"].(string))
			if sig[0] == 'A' {
				sig[0] = 'B'
			} else {
				sig[0] = 'A'
			}
			m["s"] = string(sig)
			ws[i], _ = json.Marshal(m)
		}
	}
	a.change(room, Change{Kind: core.EntryAdd, Target: junkNode(3), Name: "j", History: true})
	net.tamper = func(_, _ string, r *wire.PullResponse) { strip(r.Page); strip(r.Log.Entries) }
	_, _ = b.pullFrom(room, a, PullOpts{})
	if stripped < 2 {
		t.Fatalf("the response reached the requester with %d spoiled wires, want a page and an entry", stripped)
	}
	if _, ok := b.held(room, x2); ok {
		t.Fatal("a record whose signature does not verify was stored from a page")
	}
	if slices.Contains(b.state(room).Members, junkNode(3)) {
		t.Fatal("an entry whose signature does not verify admitted a machine")
	}
	net.tamper = nil
	a.x.atRelease = nil
	before := stripped
	b2 := &tamperLink{PullTransport: b.net.link(b.id), fn: func(q *wire.PullRequest) { strip(q.Offer) }}
	b.x.t = b2
	_, _ = b.pullFrom(room, a, PullOpts{Offer: true})
	if stripped == before {
		t.Fatal("the offer carried no record to spoil")
	}

	if _, ok := b.held(room, x2); !ok {
		t.Fatal("an untampered page of the same pull did not store the record")
	}
	if _, ok := a.held(room, y2); ok {
		t.Fatal("a record whose signature does not verify was stored from an offer")
	}
}

type tamperLink struct {
	wire.PullTransport
	fn func(*wire.PullRequest)
}

func (l *tamperLink) Pull(ctx context.Context, peer string, q *wire.PullRequest) (*wire.PullResponse, error) {
	c := *q
	c.Offer = slices.Clone(q.Offer)
	l.fn(&c)
	return l.PullTransport.Pull(ctx, peer, &c)
}

func TestAPageRecordOfAnAuthorNotAskedIsRefusedBeforeAnythingIsApplied(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	b.send(room, "bob", "b's own")
	b.mustPull(room, a, PullOpts{})
	a.mustPull(room, b, PullOpts{})
	id := a.send(room, "alice", "asked")
	c := newLNode(t, "c", a.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea", History: true})
	c.pin(room, a.lnode)
	c.pull(room, a.lnode)
	b.pull(room, a.lnode)
	c.register("carol")
	other := c.send(room, "carol", "not asked")
	var extra json.RawMessage
	for _, r := range c.records(room) {
		if r.ID() == other {
			extra = r.Wire()
		}
	}
	net.tamper = func(_, _ string, r *wire.PullResponse) {
		if r.Detail != nil {
			if _, asked := r.Detail[c.id]; !asked {
				r.Page = append(r.Page, extra)
			}
		}
	}
	if _, err := b.pullFrom(room, a, PullOpts{}); err == nil {
		t.Fatal("accepted")
	}
	for _, x := range []string{id, other} {
		if _, ok := b.held(room, x); ok {
			t.Fatal("something of it was applied")
		}
	}
}

func TestARecordThatIsNotNextIsNotStored(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	a.send(room, "alice", "one")
	two := a.send(room, "alice", "two")
	dropped := false
	net.tamper = func(_, _ string, r *wire.PullResponse) {
		if len(r.Page) > 1 {
			r.Page = r.Page[1:]
			dropped = true
		}
	}
	_, _ = b.pullFrom(room, a, PullOpts{})
	if !dropped {
		t.Fatal("no page held two records for the tamper to drop the first of")
	}
	if _, ok := b.held(room, two); ok {
		t.Fatal("a record that is not the next of its stream was stored")
	}

	net.tamper = nil
	b.mustPull(room, a, PullOpts{})
	if _, ok := b.held(room, two); !ok {
		t.Fatal("the record was not stored once its predecessor came")
	}
}
