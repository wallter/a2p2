package peer

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// alertsOf are the network alerts the daemon's surface derives from ch
// for peer at now (node.TransportAlerts).
func alertsOf(ch *Chooser, peer string, now time.Time) []node.Alert {
	return node.TransportAlerts(now, []node.PeerReach{{Node: peer, Name: "hosted", PeerTransport: ch.Status(peer)}})
}

func hasAlert(as []node.Alert, word string) bool {
	for _, a := range as {
		if a.Kind == node.AlertNetwork && strings.Contains(a.Text, word) {
			return true
		}
	}
	return false
}

// The fallback alert is there from the first moment of a fallback, while
// the peer is reached over the link, and goes the moment a re-probe puts
// it back on pinned.
//
// Requirements: N1, N2
func TestFallbackAlertLastsWholeFallback(t *testing.T) {
	r := newChooserRig(t, nil, ChooserOpts{}, true)
	if as := alertsOf(r.ch, r.peer, time.Now()); hasAlert(as, "pinned connections fail") {
		t.Fatalf("alert before any failure: %+v", as)
	}
	if _, err := r.ch.Pull(bgCtx, r.peer, opening()); err != nil {
		t.Fatal(err)
	}
	st := r.ch.Status(r.peer)
	as := alertsOf(r.ch, r.peer, time.Now())
	if !hasAlert(as, "pinned connections fail since") || !hasAlert(as, "network operator can read") || as[0].Since != st.FallbackSince {
		t.Fatalf("no fallback alert at its start: %+v", as)
	}
	// Still in fallback after more pulls and a failed probe, an hour on.
	for range 2 {
		if _, err := r.ch.Pull(bgCtx, r.peer, opening()); err != nil {
			t.Fatal(err)
		}
	}
	r.ch.dueAll()
	r.ch.reprobe(bgCtx)
	if as := alertsOf(r.ch, r.peer, time.Now().Add(time.Hour)); !hasAlert(as, "pinned connections fail") {
		t.Fatalf("alert gone during the fallback: %+v", as)
	}
	r.sw.up.Store(true)
	r.ch.dueAll()
	r.ch.reprobe(bgCtx)
	if as := alertsOf(r.ch, r.peer, time.Now()); hasAlert(as, "pinned connections fail") {
		t.Fatalf("alert after the fallback ended: %+v", as)
	}
}

// The fallback alert is derived from the stored predicate: after a
// restart in fallback it is there before any pull of the new run.
//
// Requirements: N1, N2
func TestDowngradeAlertSurvivesRestart(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	book, err := node.LoadAddrBook(bgCtx, st)
	if err != nil {
		t.Fatal(err)
	}
	r := newChooserRig(t, book, ChooserOpts{}, true)
	if _, err := r.ch.Pull(bgCtx, r.peer, opening()); err != nil {
		t.Fatal(err)
	}
	book2, err := node.LoadAddrBook(bgCtx, st)
	if err != nil {
		t.Fatal(err)
	}
	book2.Learn(r.peer, r.addrs, time.Now())
	book2.SetLinkPeers(map[string]string{r.peer: r.f.url})
	pc := NewPullClient(r.me, book2)
	defer pc.Close()
	link := NewILinkClient(r.me)
	defer link.Close()
	ch := NewChooser(pc, NewFileClient(pc), NewJoinClient(r.me), book2, ChooserOpts{Link: link})
	if as := alertsOf(ch, r.peer, time.Now()); !hasAlert(as, "pinned connections fail since") {
		t.Fatalf("no alert after the restart: %+v", as)
	}
}

// Downgrade: without a link decision, a peer whose pinned addresses all
// fail is not reached over its link URL, and no fallback alert is shown;
// the unreachable alert is, after 10 minutes.
//
// Requirements: N1, N2
func TestPinnedFailureDoesNotUseLinkWithoutDecision(t *testing.T) {
	r := newChooserRig(t, nil, ChooserOpts{}, false)
	for range 3 {
		if _, err := r.ch.Pull(bgCtx, r.peer, opening()); err == nil {
			t.Fatal("pull over failing pinned addresses succeeded")
		}
	}
	if _, failing := r.book.PinnedFailing(r.peer); !failing {
		t.Fatal("the predicate does not hold")
	}
	if st := r.ch.Status(r.peer); st.Transport != TransportPinned || r.f.helloCount() != 0 {
		t.Fatalf("status %+v, %d hellos", st, r.f.helloCount())
	}
	as := alertsOf(r.ch, r.peer, r.ch.start.Add(11*time.Minute))
	if hasAlert(as, "pinned connections fail") || !hasAlert(as, "unreachable over pinned") {
		t.Fatalf("alerts %+v", as)
	}
}

// With the link only, a link that does not answer for 10 minutes raises
// the unreachable alert with the transport and the reason; a verified
// answer clears it, and it comes back 10 minutes after that answer.
//
// Requirements: N1, N2
func TestUnreachableAlertInLinkOnly(t *testing.T) {
	r := newChooserRig(t, nil, ChooserOpts{LinkOnly: true}, true)
	down := make(chan bool, 1)
	down <- true
	r.f.setBefore(func(w http.ResponseWriter, _ *http.Request, _ string) bool {
		d := <-down
		down <- d
		if d {
			unsigned(w, 503, "unavailable")
		}
		return d
	})
	_, err := r.ch.Pull(bgCtx, r.peer, opening())
	mustLinkErr(t, "down", err)
	start := r.ch.Status(r.peer).UnreachableSince
	if start.IsZero() || start.Before(r.ch.start) {
		t.Fatalf("unreachable since %v, the Chooser started %v", start, r.ch.start)
	}
	if as := alertsOf(r.ch, r.peer, start.Add(9*time.Minute)); hasAlert(as, "unreachable") {
		t.Fatalf("alert before 10 minutes: %+v", as)
	}
	as := alertsOf(r.ch, r.peer, start.Add(10*time.Minute))
	if !hasAlert(as, "unreachable over link since") || !hasAlert(as, "503") {
		t.Fatalf("no unreachable alert with its reason: %+v", as)
	}
	<-down
	down <- false
	if _, err := r.ch.Pull(bgCtx, r.peer, opening()); err != nil {
		t.Fatal(err)
	}
	verified := r.ch.Status(r.peer).Verified
	if as := alertsOf(r.ch, r.peer, verified.Add(9*time.Minute)); hasAlert(as, "unreachable") {
		t.Fatalf("alert after a verified answer: %+v", as)
	}
	if as := alertsOf(r.ch, r.peer, verified.Add(10*time.Minute)); !hasAlert(as, "unreachable over link") {
		t.Fatalf("no alert 10 minutes after the last answer: %+v", as)
	}
	// A peer with nothing to dial is never called unreachable.
	if as := node.TransportAlerts(start.Add(time.Hour), []node.PeerReach{{Node: r.me.NodeID(), PeerTransport: r.ch.Status(r.me.NodeID())}}); len(as) != 0 {
		t.Fatalf("alert for a peer with nothing to dial: %+v", as)
	}
}

// A peer that first has something to dial long after the Chooser started
// is counted from then, not from the start.
//
// Requirements: N1, N2
func TestUnreachableCountsFromWhenAPeerBecameDialable(t *testing.T) {
	r := newChooserRig(t, nil, ChooserOpts{}, false)
	other := newID(t).NodeID()
	later := r.ch.start.Add(time.Hour)
	r.ch.now = func() time.Time { return later }
	if st := r.ch.Status(other); !st.UnreachableSince.IsZero() {
		t.Fatalf("nothing to dial, yet %+v", st)
	}
	r.book.Learn(other, []string{"192.0.2.44:7423"}, later)
	st := r.ch.Status(other)
	if !st.UnreachableSince.Equal(later) {
		t.Fatalf("unreachable since %v, want %v", st.UnreachableSince, later)
	}
	if as := alertsOf(r.ch, other, later.Add(time.Minute)); hasAlert(as, "unreachable") {
		t.Fatalf("alerted a minute after it became dialable: %+v", as)
	}
}
