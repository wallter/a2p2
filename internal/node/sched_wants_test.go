package node

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

// wnode is a scheduled node with files.
type wnode struct {
	*snode
	f *Files
}

// wantsPair is two scheduled nodes with files; b can always dial a, and a
// can dial b only with bothDial.
func wantsPair(t *testing.T, bothDial bool) (net *recNet, a, b *wnode, room string) {
	t.Helper()
	net = newRecNet()
	fn := newMemFiles(net.memNet)
	sa, sb := newSNode(t, "a", net), newSNode(t, "b", net)
	room = sgroup(t, sa, sb)
	net.memNet.mu.Lock()
	net.noInbound[sb.id] = !bothDial
	net.memNet.mu.Unlock()
	files := func(n *snode) *wnode {
		f := NewFiles(n.r, memFileLink{fn, n.id}, FilesOpts{})
		n.x.UseFiles(f)
		fn.mu.Lock()
		fn.nodes[n.id] = f
		fn.mu.Unlock()
		if err := f.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := n.st.SetFilesAsk(context.Background(), room, false); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); f.Run(ctx, time.Minute) }()
		t.Cleanup(func() { cancel(); <-done; f.Close() })
		return &wnode{n, f}
	}
	a, b = files(sa), files(sb)
	schedule(t, net, sa, sb)
	net.run(t, time.Minute)
	return net, a, b, room
}

func (n *wnode) sendFile(room, text string) string {
	n.t.Helper()
	p := filepath.Join(n.t.TempDir(), "f.txt")
	if err := os.WriteFile(p, []byte("content of "+text), 0o600); err != nil {
		n.t.Fatal(err)
	}
	res, err := n.f.RequestSend(context.Background(), FileSend{Draft: Draft{Room: room, Agent: n.name, Text: text}, Files: []string{p}})
	if err != nil || res.State != RequestSent {
		n.t.Fatalf("send with a file: %+v %v", res, err)
	}
	return res.Message
}

func TestPlainMailAfterFileMessagesArrivesAtOnceInBothDirections(t *testing.T) {
	t.Parallel()
	for _, bothDial := range []bool{false, true} {
		for _, gap := range []time.Duration{500 * time.Millisecond, 2 * time.Second, 70 * time.Second} {
			t.Run(fmt.Sprintf("both dial %v, every %v", bothDial, gap), func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) {
					net, a, b, room := wantsPair(t, bothDial)
					pass := func(w, r *wnode, text string, file bool) {
						at := net.clock.Now()
						var id string
						if file {
							id = w.sendFile(room, text)
						} else {
							id = w.send(room, text)
						}
						awaitAt(t, net, r.snode, room, id, at, 50*time.Millisecond, text)
						net.run(t, gap)
					}
					for i := range 12 {
						pass(b, a, fmt.Sprintf("b to a, file %d", i), true)
						pass(b, a, fmt.Sprintf("b to a, plain %d", i), false)
						pass(a, b, fmt.Sprintf("a to b, plain %d", i), false)
						pass(a, b, fmt.Sprintf("a to b, file %d", i), true)
					}
					for i := range 5 {
						pass(b, a, fmt.Sprintf("b to a, file %d in a row", i), true)
					}
					pass(a, b, "a to b after the files", false)
				})
			})
		}
	}
}

// answerAtOnce makes a answer every waiting pull of b at once, with what want gives.
func answerAtOnce(net *recNet, a, b *wnode, want func() []wire.PullWant) {
	a.x.after = func(time.Duration) <-chan time.Time {
		ch := make(chan time.Time, 1)
		ch <- time.Now()
		return ch
	}
	net.memNet.mu.Lock()
	defer net.memNet.mu.Unlock()
	net.tamper = func(from, to string, resp *wire.PullResponse) {
		if from == b.id && to == a.id {
			resp.Want = want()
		}
	}
}

// A member that wants every file there is, over and over, gets each counted
// WantTries times and no more.
func TestAMemberThatWantsEveryFileForEverIsBackedOffOnceTheTriesAreSpent(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net, a, b, room := wantsPair(t, false)
		var all []wire.PullWant
		for i := range 10 {
			all = append(all, b.manifestWant(room, b.sendFile(room, fmt.Sprint("file ", i))))
			net.run(t, time.Second)
		}
		k := 0
		answerAtOnce(net, a, b, func() []wire.PullWant { k++; return []wire.PullWant{all[k%len(all)]} })
		start := net.clock.Now()
		b.send(room, "one write")
		net.run(t, 2*time.Hour)
		n, _ := requests(net.sent(), b.id, a.id, start, start.Add(90*time.Minute))
		rest, _ := requests(net.sent(), b.id, a.id, start.Add(90*time.Minute), start.Add(2*time.Hour))
		t.Logf("%d requests in 90 minutes, %d in the next 30", n, rest)
		if n > core.WantTries*len(all)+50 || rest > 12 {
			t.Fatalf("%d requests in 90 minutes, %d in the next 30: not backed off", n, rest)
		}
	})
}

// A change of the room ends a spin back-off, whoever made it. The changes here
// give a nothing to take, as when a itself wrote them.
func TestAPeerThatAnswersAtOnceWhileTheRoomKeepsChangingGetsAboutOneExchangeASecond(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net, a, b, room := wantsPair(t, false)
		answerAtOnce(net, a, b, func() []wire.PullWant { return nil })
		net.run(t, 10*time.Minute)
		start := net.clock.Now()
		for range 600 {
			b.m.wakes.touch(room)
			net.run(t, 100*time.Millisecond)
		}
		n, _ := requests(net.sent(), b.id, a.id, start, net.clock.Now())
		t.Logf("%d requests in a minute of changes every 100 ms", n)
		if n < 30 || n > 90 {
			t.Fatalf("%d requests in a minute, want about 60", n)
		}
	})
}

func TestAMemberThatSendsWantsForEverIsBackedOff(t *testing.T) {
	t.Parallel()
	hash := func(s string) string { h := sha512.Sum384([]byte(s)); return hex.EncodeToString(h[:]) }
	id := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	for _, c := range []struct {
		name string
		// want gives the want of the k-th answer; real is one b can serve.
		want func(k int, real wire.PullWant) wire.PullWant
	}{
		{"the same want, already served", func(_ int, real wire.PullWant) wire.PullWant { return real }},
		{"unknown messages", func(k int, _ wire.PullWant) wire.PullWant {
			return wire.PullWant{M: id(fmt.Sprint("m", k)), V: id(fmt.Sprint("v", k)), H: hash(fmt.Sprint(k))}
		}},
		{"files the message does not list", func(k int, real wire.PullWant) wire.PullWant {
			return wire.PullWant{M: real.M, V: real.V, H: hash(fmt.Sprint(k))}
		}},
		{"versions the message does not have", func(k int, real wire.PullWant) wire.PullWant {
			return wire.PullWant{M: real.M, V: id(fmt.Sprint("v", k)), H: real.H}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				net, a, b, room := wantsPair(t, false)
				msg := b.sendFile(room, "one file")
				net.run(t, 5*time.Minute)
				real := b.manifestWant(room, msg)
				k := 0
				answerAtOnce(net, a, b, func() []wire.PullWant { k++; return []wire.PullWant{c.want(k, real)} })
				start := net.clock.Now()
				b.send(room, "one write")
				net.run(t, 30*time.Minute)
				n, _ := requests(net.sent(), b.id, a.id, start, start.Add(time.Minute))
				rest, _ := requests(net.sent(), b.id, a.id, start.Add(20*time.Minute), start.Add(30*time.Minute))
				t.Logf("%d requests in the first minute, %d in the last ten", n, rest)
				if n > 20 || rest > 5 {
					t.Fatalf("%d requests in the first minute (at most 20), %d in the last ten (at most 5): not backed off", n, rest)
				}
				at := net.clock.Now()
				awaitAt(t, net, a.snode, room, b.send(room, "during the back-off"), at, 50*time.Millisecond, "a write during the back-off")
			})
		})
	}
}

func TestAWantCountsAsWorkForItsTriesAndAgainAfterItsLife(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net, a, b, room := wantsPair(t, false)
		net.memNet.mu.Lock()
		net.down[a.id] = true
		net.memNet.mu.Unlock()
		ws := []wire.PullWant{b.manifestWant(room, b.sendFile(room, "a file"))}
		counts := func(want bool, what string) {
			t.Helper()
			if got := b.f.newWork(t.Context(), room, a.id, ws); got != want {
				t.Fatalf("%s: counts as work %v, want %v", what, got, want)
			}
		}
		counts(true, "the first")
		counts(false, "again at once")
		// The repeat travelled 200 ms faster than the want before it.
		net.run(t, core.WantRepeat-200*time.Millisecond)
		counts(true, "the second")
		net.run(t, core.WantRepeat)
		counts(true, "the third")
		net.run(t, core.WantRepeat)
		counts(false, "one more than an honest peer sends")
		net.run(t, core.WantLife)
		counts(true, "after its life")
	})
}

func TestAChangeOfTheRoomEndsASpinBackOffButNotOneAfterARefusal(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		room := sgroup(t, a, b)
		s := NewScheduler(a.x, SchedOpts{Now: net.clock.Now, After: net.clock.After, Jitter: func() float64 { return 0.5 }})
		left := func() time.Duration { return max(0, s.peers[[2]string{room, b.id}].until.Sub(net.clock.Now())) }
		for range 6 {
			s.spun(room, b.id, true, 10)
		}
		for _, seq := range []uint64{9, 10} {
			if s.changed(room, seq); left() != 32*time.Second {
				t.Fatalf("change %d, no later than the spin at 10, left %v of 32s", seq, left())
			}
		}
		if s.changed(room, 11); left() != SchedBackoffMin {
			t.Fatalf("a later change left %v, want %v", left(), SchedBackoffMin)
		}
		net.run(t, SchedBackoffMin)
		s.spun(room, b.id, true, 11)
		net.run(t, 5*time.Second)
		if s.changed(room, 12); left() != 0 {
			t.Fatalf("a change 5s after the spin left %v", left())
		}
		e := wire.Refuse(429, wire.CodeRateLimited, "")
		e.RetryAfter = time.Minute
		s.failed(room, b.id, e)
		if s.changed(room, 13); left() != time.Minute {
			t.Fatalf("a change left %v of a refusal's minute", left())
		}
	})
}

// manifestWant is the want of the file list of a message n sent.
func (n *wnode) manifestWant(room, msg string) (w wire.PullWant) {
	n.t.Helper()
	if err := n.st.View(context.Background(), func(rd *store.Reader) error {
		recs, err := rd.FileRecords(room)
		for _, r := range recs {
			if r.Msg == msg {
				w = wire.PullWant{M: msg, V: r.Record, H: r.Manifest}
			}
		}
		return err
	}); err != nil || w.M == "" {
		n.t.Fatalf("no file record of the message: %v", err)
	}
	return w
}
