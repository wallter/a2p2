package node

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"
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

func TestAFileListThatNeverComesHoldsItsMessageBackOnce(t *testing.T) {
	inListScene(t, listGone, func(e *listScene) {
		ch := e.start(context.Background(), InboxOpts{Wait: time.Minute})
		id := e.file("with a file")
		r := <-ch
		wantTook(e.t, r, FileListHold)
		if es := r.v.Entries; len(es) != 1 || es[0].ID != id || !es[0].FilesPending {
			e.t.Fatalf("not the message without its list: %+v", es)
		}
		wantTook(e.t, e.read(InboxOpts{Wait: time.Minute}), 0)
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
	inListScene(t, listGone, func(e *listScene) {
		ch := e.start(context.Background(), InboxOpts{Wait: FileListHold / 2})
		e.file("with a file")
		r := <-ch
		wantTook(e.t, r, FileListHold/2)
		if len(r.v.Entries) != 1 {
			e.t.Fatalf("the message was not delivered at the deadline: %+v", r.v)
		}
	})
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
