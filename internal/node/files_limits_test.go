package node

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func TestAnApprovalOfAnExpiredSendCopiesNoBlob(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	ctx := context.Background()
	res, err := a.f.RequestSend(ctx, FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "too late"},
		Files: []string{writeSource(t, "x.txt", "never copied"), writeSource(t, "y.txt", "nor this")}})
	if err != nil {
		t.Fatal(err)
	}
	*a.clock = a.clock.Add(core.StagingLife + time.Minute)
	c, err := a.f.ApproveSend(ctx, res.Request, res.Terms)
	if err != nil || c.State != store.RequestDeclined || c.Reason != store.ReasonSendExpired {
		t.Fatalf("an approval after the request's life: %+v %v", c, err)
	}
	dir := filepath.Join(a.st.FileRoot(), "blobs", room)
	if ents, err := os.ReadDir(dir); !errors.Is(err, os.ErrNotExist) {
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
		}
		t.Errorf("the room's blob directory was written for an expired request: %v %v", names, err)
	}
	if left, used := unnamedBlobs(t, a, room); len(left) != 0 || used != 0 {
		t.Fatalf("left behind: blobs %v, usage %d", left, used)
	}
	if len(a.records(room)) != 0 {
		t.Fatal("an expired request published a record")
	}
}

func TestExpiredSendRequestIsExcludedFromPendingAndDeclinedOnConfirm(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	ctx := context.Background()
	s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	res1, err := a.f.RequestSend(ctx, FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "approve late"},
		Files: []string{writeSource(t, "a.txt", "alpha")}})
	if err != nil {
		t.Fatal(err)
	}
	res2, err := a.f.RequestSend(ctx, FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "decline late"},
		Files: []string{writeSource(t, "b.txt", "beta")}})
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.Waiting(ctx)
	if err != nil || len(before) != 2 {
		t.Fatalf("waiting before expiry: %+v %v", before, err)
	}
	shown := map[string]string{}
	for _, v := range before {
		if v.Created.IsZero() {
			t.Fatalf("missing Created on waiting request: %+v", v)
		}
		shown[v.ID] = v.Text
	}

	setClock := func(t time.Time) { *a.clock = t }
	setClock(a.clock.Add(core.StagingLife))

	if qs, err := a.r.Requests(ctx); err != nil || len(qs) != 0 {
		t.Fatalf("Rooms.Requests returned expired send requests: %+v %v", qs, err)
	}
	if qs, err := a.r.pending(ctx, room); err != nil || len(qs) != 0 {
		t.Fatalf("Rooms.pending returned expired send requests: %+v %v", qs, err)
	}
	if info, err := a.r.Info(ctx, room); err != nil || len(info.Requests) != 0 {
		t.Fatalf("Rooms.Info returned expired send requests: %+v %v", info.Requests, err)
	}
	if rs, err := a.r.List(ctx); err != nil {
		t.Fatal(err)
	} else {
		for _, r := range rs {
			if len(r.Requests) != 0 {
				t.Fatalf("Rooms.List returned expired send requests in %s: %+v", r.ID, r.Requests)
			}
		}
	}
	if as, err := a.r.Alerts(ctx); err != nil {
		t.Fatal(err)
	} else {
		for _, al := range as {
			if al.Kind == AlertRequest {
				t.Fatalf("Rooms.Alerts returned expired send request: %+v", al)
			}
		}
	}
	if vs, err := s.Waiting(ctx); err != nil || len(vs) != 0 {
		t.Fatalf("Surface.Waiting returned expired send requests: %+v %v", vs, err)
	}
	if st, err := s.Status(ctx); err != nil || st.Waiting != 0 {
		t.Fatalf("Surface.Status waiting = %d, %v", st.Waiting, err)
	}
	if ps, err := s.PageStatus(ctx); err != nil || len(ps.Requests) != 0 || ps.Status.Waiting != 0 {
		t.Fatalf("Surface.PageStatus returned expired send requests: %+v %v", ps.Requests, err)
	}

	c1, err := s.Confirm(ctx, res1.Request, true, false, res1.Terms, shown[res1.Request])
	if err != nil || c1.State != store.RequestDeclined || c1.Reason != store.ReasonSendExpired {
		t.Fatalf("Surface.Confirm approve on expired send: %+v %v", c1, err)
	}
	if q, err := a.st.GetRequest(ctx, res1.Request); err != nil || q.State != store.RequestDeclined || q.Reason != store.ReasonSendExpired {
		t.Fatalf("stored request after expired approve: %+v %v", q, err)
	}
	var ue *UserError
	if _, err := s.Confirm(ctx, res1.Request, true, false, res1.Terms, shown[res1.Request]); !errors.As(err, &ue) || ue.Code != ErrorNotFound {
		t.Fatalf("repeat Surface.Confirm after decline: %v", err)
	}

	c2, err := s.Confirm(ctx, res2.Request, false, false, "", shown[res2.Request])
	if err != nil || c2.State != store.RequestDeclined || c2.Reason != store.ReasonSendExpired {
		t.Fatalf("Surface.Confirm decline on expired send: %+v %v", c2, err)
	}
	if len(a.records(room)) != 0 {
		t.Fatal("expired requests published records")
	}
}

func TestExpiredSendConfirmValidatesTextAndTermsBeforeDeclining(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	ctx := context.Background()
	s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	res, err := a.f.RequestSend(ctx, FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "check guards"},
		Files: []string{writeSource(t, "g.txt", "guarded bytes")}})
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.Waiting(ctx)
	if err != nil || len(before) != 1 {
		t.Fatalf("waiting before expiry: %+v %v", before, err)
	}
	shown := before[0].Text
	sha := res.Files[0].SHA384
	size := res.Files[0].Size

	setClock := func(tm time.Time) { *a.clock = tm }
	setClock(a.clock.Add(core.StagingLife))

	assertIntact := func(caseName string) {
		t.Helper()
		q, err := a.st.GetRequest(ctx, res.Request)
		if err != nil || q.State != store.RequestPending {
			t.Fatalf("%s: request state = %+v %v, want pending", caseName, q, err)
		}
		if err := a.st.CheckStaged(res.Request, 0, sha, size); err != nil {
			t.Fatalf("%s: staged file was not kept intact: %v", caseName, err)
		}
	}

	for _, approve := range []bool{true, false} {
		if _, err := s.Confirm(ctx, res.Request, approve, false, res.Terms, "stale text"); err == nil || err.Error() != RequestChangedText {
			t.Fatalf("stale text (approve=%v): got %v, want %q", approve, err, RequestChangedText)
		}
		assertIntact("stale text")
	}

	for _, badTerms := range []string{"", strings.Repeat("00", 48)} {
		var ue *UserError
		if _, err := s.Confirm(ctx, res.Request, true, false, badTerms, shown); !errors.As(err, &ue) || ue.Code != ErrorTermsChanged {
			t.Fatalf("bad terms %q: got %v, want %s", badTerms, err, ErrorTermsChanged)
		}
		assertIntact("bad terms")
	}

	c, err := s.Confirm(ctx, res.Request, true, false, res.Terms, shown)
	if err != nil || c.State != store.RequestDeclined || c.Reason != store.ReasonSendExpired {
		t.Fatalf("valid confirm after guards: %+v %v", c, err)
	}
	if q, err := a.st.GetRequest(ctx, res.Request); err != nil || q.State != store.RequestDeclined || q.Reason != store.ReasonSendExpired {
		t.Fatalf("stored request after valid confirm: %+v %v", q, err)
	}
}

func TestExpiredSendRequestsDoNotConsumePendingCap(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	ctx := context.Background()

	src := writeSource(t, "cap.txt", "small")
	for i := range MaxPendingRequests {
		if _, err := a.f.RequestSend(ctx, FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "fill"},
			Files: []string{src}}); err != nil {
			t.Fatalf("fill %d: %v", i, err)
		}
	}

	var ue *UserError
	if _, err := a.f.RequestSend(ctx, FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "over cap"},
		Files: []string{src}}); !errors.As(err, &ue) || ue.Code != ErrorRateLimited {
		t.Fatalf("33rd live request: got %v, want %s", err, ErrorRateLimited)
	}

	setClock := func(tm time.Time) { *a.clock = tm }
	setClock(a.clock.Add(core.StagingLife))

	res, err := a.f.RequestSend(ctx, FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "after expiry"},
		Files: []string{src}})
	if err != nil || res.State != "waiting" || res.Request == "" {
		t.Fatalf("send after 32 expired requests: %+v %v", res, err)
	}
	qs, err := a.r.Requests(ctx)
	if err != nil || len(qs) != 1 || qs[0].ID != res.Request {
		t.Fatalf("pending requests after expiry + new send: %+v %v", qs, err)
	}
}

func TestAnApprovalAfterTheRequestExpiredPublishesNothing(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	res, err := a.f.RequestSend(context.Background(), FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "late"},
		Files: []string{writeSource(t, "x.txt", "too late")}})
	if err != nil {
		t.Fatal(err)
	}
	*a.clock = a.clock.Add(core.StagingLife + time.Minute)
	c, err := a.f.ApproveSend(context.Background(), res.Request, res.Terms)
	if err != nil || c.State == store.RequestApproved {
		t.Fatalf("%+v %v", c, err)
	}
	if len(a.records(room)) != 0 {
		t.Fatal("an expired request published a record")
	}
}

func TestAStagedSendOverTheBudgetIsRefusedBeforeAByteIsCopied(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	a.st.SetFileBudgets(10, 0)
	_, err := a.f.RequestSend(context.Background(), FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "big"},
		Files: []string{writeSource(t, "x.txt", "more than ten bytes")}})
	var ue *UserError

	if !errors.As(err, &ue) || ue.CodeOf() != ErrorInvalid ||
		!strings.Contains(ue.Msg, "not enough space for files") || !strings.Contains(ue.Msg, "19 bytes") {
		t.Fatalf("over the budget: %v", err)
	}
}
