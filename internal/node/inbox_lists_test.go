package node

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func TestAWaitingInboxReturnsAMessageWithItsFileListWhenTheListComesLater(t *testing.T) {
	inListScene(t, !listGone, func(e *listScene) {
		ch := e.start(context.Background(), InboxOpts{Wait: time.Minute})
		id := e.file("with a file")
		e.wantHolding(ch)
		time.Sleep(60 * time.Millisecond)
		e.open()
		r := <-ch
		wantTook(e.t, r, 60*time.Millisecond)
		if es := r.v.Entries; len(es) != 1 || es[0].ID != id || es[0].FilesPending || len(es[0].Files) != 1 {
			e.t.Fatalf("not one entry with its file: %+v", es)
		}
	})
}

func TestAMarkedWaitReportsOnlyOnceTheFileListsAreHere(t *testing.T) {
	for _, signal := range []bool{false, true} {
		t.Run("signalOnly="+strconv.FormatBool(signal), func(t *testing.T) {
			inListScene(t, !listGone, func(e *listScene) {
				ch := e.start(context.Background(), InboxOpts{Wait: time.Minute, Mark: true, SignalOnly: signal})
				e.file("with a file")
				e.text("newer, without one")
				e.wantHolding(ch)
				time.Sleep(60 * time.Millisecond)
				e.open()
				r := <-ch
				wantTook(e.t, r, 60*time.Millisecond)
				if r.v.Unread != 2 || r.v.Mark == "" {
					e.t.Fatalf("not one report of both messages: %+v", r.v)
				}
				if p := e.read(InboxOpts{}).v.Entries; len(p) != 2 || slices.ContainsFunc(p, func(e Entry) bool { return e.FilesPending }) {
					e.t.Fatalf("the read after the wait lacks a list: %+v", p)
				}
			})
		})
	}
}

func TestAThreadWaitReturnsTheReplyWithItsFileList(t *testing.T) {
	inListScene(t, !listGone, func(e *listScene) {
		root := e.text("root")
		r := e.read(InboxOpts{})
		if _, err := e.s.Seen(context.Background(), e.agent, []store.Read{{Key: r.v.Entries[0].Key, Version: r.v.Entries[0].Version}}); err != nil {
			e.t.Fatal(err)
		}
		before := len(e.receipts())
		ch := e.start(context.Background(), InboxOpts{Wait: time.Minute, Thread: root})
		e.idle()
		e.a.tick()
		res, err := e.a.f.RequestSend(context.Background(), FileSend{Draft: Draft{Room: e.room, Agent: "alice", Text: "reply", ReplyTo: root},
			Files: []string{writeSource(e.t, "r.txt", "reply bytes")}})
		if err != nil {
			e.t.Fatal(err)
		}
		if res.State != RequestSent {
			if _, err := e.a.f.ApproveSend(context.Background(), res.Request, res.Terms); err != nil {
				e.t.Fatal(err)
			}
		}
		e.pull()
		synctest.Wait()
		if n := len(e.receipts()); n != before {
			e.t.Fatalf("%d receipts while holding back, %d before", n, before)
		}
		time.Sleep(60 * time.Millisecond)
		e.open()
		got := <-ch
		wantTook(e.t, got, 60*time.Millisecond)
		es := got.v.ThreadEntries
		if len(es) != 2 || es[1].FilesPending || len(es[1].Files) != 1 {
			e.t.Fatalf("the reply came without its list: %+v", es)
		}
	})
}

func TestAFileListThatNeverComesHoldsItsMessageBackOnce(t *testing.T) {
	inListScene(t, listGone, func(e *listScene) {
		ch := e.start(context.Background(), InboxOpts{Wait: time.Minute, Snapshot: true})
		id := e.file("with a file")
		r := <-ch
		wantTook(e.t, r, FileListHold)
		if es := r.v.Entries; len(es) != 1 || es[0].ID != id || !es[0].FilesPending {
			e.t.Fatalf("not the message without its list: %+v", es)
		}
		for _, o := range []InboxOpts{{Snapshot: true}, {Mark: true}, {Mark: true, SignalOnly: true}, {}} {
			o.Wait = time.Minute
			wantTook(e.t, e.read(o), 0)
		}
	})
}

func TestAReadThatDoesNotWaitNeverHoldsBackForAFileList(t *testing.T) {
	inListScene(t, !listGone, func(e *listScene) {
		e.file("with a file")
		r := e.read(InboxOpts{})
		wantTook(e.t, r, 0)
		if es := r.v.Entries; len(es) != 1 || !es[0].FilesPending {
			e.t.Fatalf("not the message as held: %+v", es)
		}
	})
}

func TestMessagesWithoutTheirListsHoldOtherMailBackForOneLimitInTotal(t *testing.T) {
	inListScene(t, listGone, func(e *listScene) {
		ch := e.start(context.Background(), InboxOpts{Wait: time.Minute})
		e.file("first")
		time.Sleep(FileListHold / 3)
		e.text("other mail")
		e.file("second")
		time.Sleep(FileListHold / 3)
		e.file("third")
		e.wantHolding(ch)
		r := <-ch
		wantTook(e.t, r, FileListHold)
		if len(r.v.Entries) != 4 {
			e.t.Fatalf("%d entries, want 4: %+v", len(r.v.Entries), r.v.Entries)
		}
	})
}

func TestHoldingBackForAFileListEndsAtTheCallersDeadline(t *testing.T) {
	for name, o := range map[string]InboxOpts{"inbox": {}, "marked": {Mark: true}} {
		t.Run(name, func(t *testing.T) {
			inListScene(t, listGone, func(e *listScene) {
				o.Wait = FileListHold / 2
				ch := e.start(context.Background(), o)
				e.file("with a file")
				r := <-ch
				wantTook(e.t, r, FileListHold/2)
				if len(r.v.Entries)+r.v.Unread != 1 {
					e.t.Fatalf("the message was not delivered at the deadline: %+v", r.v)
				}
			})
		})
	}
}

func TestAWaitCancelledWhileHoldingBackRecordsNothing(t *testing.T) {
	inListScene(t, listGone, func(e *listScene) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch := e.start(ctx, InboxOpts{Wait: time.Minute})
		id := e.file("with a file")
		e.wantHolding(ch)
		cancel()
		if r := <-ch; !errors.Is(r.err, context.Canceled) || len(r.v.Entries) != 0 {
			e.t.Fatalf("a cancelled wait answered %+v %v", r.v, r.err)
		}
		if got := e.receipts(); len(got) != 0 {
			e.t.Fatalf("a cancelled wait recorded %v", got)
		}
		if es := e.read(InboxOpts{}).v.Entries; len(es) != 1 || es[0].ID != id {
			e.t.Fatalf("the message is not unread any more: %+v", es)
		}
	})
}

func TestAWaitThatSetsTheLevelHoldsBackToo(t *testing.T) {
	inListScene(t, !listGone, func(e *listScene) {
		e.file("with a file")
		ch := e.start(context.Background(), InboxOpts{Wait: time.Minute, Level: store.LevelAll})
		e.wantHolding(ch)
		e.open()
		if es := (<-ch).v.Entries; len(es) != 1 || len(es[0].Files) != 1 {
			e.t.Fatalf("not the message with its file: %+v", es)
		}
	})
}

func TestAPageThatNoLongerFitsAfterHoldingBackLeavesTheLevelAsItWas(t *testing.T) {
	inListScene(t, !listGone, func(e *listScene) {
		e.level(store.LevelAddressed)
		o := InboxOpts{Wait: time.Minute, Level: store.LevelAll, MaxBytes: 1000}
		o.Size = func(v InboxView) int {
			n := 100
			for _, e := range v.Entries {
				n += 100 + 10000*len(e.Files)
			}
			return n
		}
		id, _ := e.a.f.RequestSend(context.Background(), FileSend{Draft: Draft{Room: e.room, Agent: "alice", Text: "for lead",
			To: []core.Addressee{{Node: e.b.id, Agent: "lead"}}}, Files: []string{writeSource(e.t, "n.txt", "bytes")}})
		if id.State != RequestSent {
			if _, err := e.a.f.ApproveSend(context.Background(), id.Request, id.Terms); err != nil {
				e.t.Fatal(err)
			}
		}
		e.pull()
		ch := e.start(context.Background(), o)
		e.wantHolding(ch)
		e.open()
		if r := <-ch; r.err == nil {
			e.t.Fatalf("a page over the budget was returned: %+v", r.v)
		}
		ls, err := e.s.Levels(context.Background(), e.agent, e.room, "")
		if err != nil || len(ls) != 1 || ls[0].Level != store.LevelAddressed {
			e.t.Fatalf("the refused read changed the level: %+v %v", ls, err)
		}
		if got := e.receipts(); len(got) != 0 {
			e.t.Fatalf("the refused read recorded %v", got)
		}
	})
}

func TestAMessageBeyondThePageDoesNotHoldItBack(t *testing.T) {
	inListScene(t, listGone, func(e *listScene) {
		e.text("fills the page")
		e.file("next page")
		r := e.read(InboxOpts{Wait: time.Minute, MaxBytes: 1000, Size: func(v InboxView) int { return 600 * len(v.Entries) }})
		wantTook(e.t, r, 0)
		if len(r.v.Entries) != 1 || r.v.More != 1 {
			e.t.Fatalf("not a page of one message: %+v", r.v)
		}
	})
}

func TestMoreVersionsThanAreRememberedHoldNothingBack(t *testing.T) {
	t.Parallel()
	var h listHolds
	if at := h.limit(make([]string, maxListHolds+1), time.Now()); !at.IsZero() || len(h.until) != 0 {
		t.Fatalf("held until %v", at)
	}
}

func TestTheVersionsRememberedAsHeldAreBounded(t *testing.T) {
	t.Parallel()
	var h listHolds
	now := time.Now()
	for i := range maxListHolds + 1 {
		h.limit([]string{strconv.Itoa(i)}, now.Add(time.Duration(i)))
	}
	if len(h.until) != maxListHolds {
		t.Fatalf("%d versions remembered, limit %d", len(h.until), maxListHolds)
	}
}
