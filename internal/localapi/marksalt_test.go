package localapi

import (
	"fmt"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestASaltedMarkNeedsWaitMarkOnEveryRoute(t *testing.T) {
	a, _ := newPair(t)
	bob := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bob", Cwd: "/w/b"}).ID
	userError(t, a.c, "inbox", InboxReq{Agent: bob, MarkSalt: "s"})
	userError(t, a.c, "inbox_wait", InboxReq{Agent: bob, MarkSalt: "s"})
	userError(t, a.c, "inbox_mark", InboxReq{Agent: bob, WaitMark: true, MarkSalt: strings.Repeat("x", 257)})
}

func TestSaltedReportsAreKeptApartFromThePlainReportAndFromEachOther(t *testing.T) {
	a, _ := newPair(t)
	alice := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "alice", Cwd: "/w/a"}).ID
	bob := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bob", Cwd: "/w/b"}).ID
	call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "one", To: []string{bob}})
	unread := func(salt string) (int, string) {
		m := call[MarkResp](t, a.c, "inbox_mark", InboxReq{Agent: bob, WaitMark: true, SignalOnly: true, MarkSalt: salt})
		return m.Unread, m.Mark
	}
	commit := func(mark string) {
		t.Helper()
		if r := call[MarkCommitResp](t, a.c, "inbox_mark_commit", MarkCommitReq{Agent: bob, Mark: mark}); r.Unconfirmed {
			t.Fatal("commit refused")
		}
	}
	n, mark := unread("a")
	if n != 1 {
		t.Fatalf("salted a: %d", n)
	}
	commit(mark)
	if n, _ := unread("a"); n != 0 {
		t.Fatalf("salted a after commit: %d", n)
	}
	if n, _ := unread("b"); n != 1 {
		t.Fatalf("salted b: %d", n)
	}
	if n, _ := unread(""); n != 1 {
		t.Fatalf("plain after a salted commit: %d", n)
	}
}

func TestManySaltedCommitsNeverEvictAPlainReportAndRetiringForgetsASalt(t *testing.T) {
	a, _ := newPair(t)
	alice := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "alice", Cwd: "/w/a"}).ID
	bob := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bob", Cwd: "/w/b"}).ID
	call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "one", To: []string{bob}})
	read := func(salt string) MarkResp {
		return call[MarkResp](t, a.c, "inbox_mark", InboxReq{Agent: bob, WaitMark: true, SignalOnly: true, MarkSalt: salt})
	}
	commit := func(mark string) {
		t.Helper()
		call[MarkCommitResp](t, a.c, "inbox_mark_commit", MarkCommitReq{Agent: bob, Mark: mark})
	}
	commit(read("").Mark)
	for i := range 2100 {
		commit(read(fmt.Sprintf("salt-%d", i)).Mark)
	}
	if n := read("").Unread; n != 0 {
		t.Fatalf("a plain report was evicted by salted ones: %d unread", n)
	}
	commit(read("keep").Mark)
	call[MarkCommitResp](t, a.c, "inbox_mark_commit", MarkCommitReq{Agent: bob, RetireSalt: "keep"})
	if n := read("keep").Unread; n != 1 {
		t.Fatalf("a retired salt still remembers its report: %d", n)
	}
}
