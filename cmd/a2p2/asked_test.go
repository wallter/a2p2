package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

func TestAWaitThatExcludesAnAuthorSleepsThroughItsMailAndWakesOnOthers(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.mailBob(t, "alice", "chatter")
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--not-from", "alice", "--wait", "1")
	if exitCode(err) != 3 {
		t.Fatalf("mail of an excluded author woke the wait: %q %v", out, err)
	}
	out, _, err = d.run(t, false, "", "inbox", "--as", "bob", "--not-from", "alice")
	if err != nil || !strings.Contains(out, "no matching unread messages") {
		t.Fatalf("%q %v", out, err)
	}
	d.mailBob(t, "carol", "news")
	out, _, err = d.run(t, false, "", "wait", "--as", "bob", "--not-from", "alice", "--print", "--wait", "5")
	if err != nil || !strings.Contains(out, "news") || strings.Contains(out, "chatter") {
		t.Fatalf("%q %v", out, err)
	}
	out, _, err = d.run(t, false, "", "inbox", "--as", "bob")
	if err != nil || !strings.Contains(out, "chatter") || strings.Count(out, "[only you]") != 2 {
		t.Fatalf("the excluded mail stays unread: %q %v", out, err)
	}
}

func TestReplyAllOnTheCommandLineNamesTheSilentAddressees(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	registerBob(t, d)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "carol"); err != nil {
		t.Fatal(err)
	}
	id, _, err := d.run(t, false, "", "send", "--as", "alice", "--to", "bob", "--to", "carol", "question")
	if err != nil {
		t.Fatal(err)
	}
	id = strings.TrimSpace(id)
	if _, _, err := d.run(t, false, "", "reply", "--as", "bob", "--all", "--to", "alice", id, "x"); exitCode(err) != 2 {
		t.Fatalf("--all with --to: %v", err)
	}
	_, serr, err := d.run(t, false, "", "reply", "--as", "bob", "--all", id, "answer")
	if err != nil || !strings.Contains(serr, "to alice@") || !strings.Contains(serr, "carol@") {
		t.Fatalf("%q %v", serr, err)
	}
	// alice has bob's answer waiting, and hears of it when she next sends.
	_, serr, err = d.run(t, false, "", "send", "--as", "alice", "--to", "carol", "more")
	if err != nil || !strings.Contains(serr, "1 new unread, newest from bob@") {
		t.Fatalf("%q %v", serr, err)
	}
}

func TestTheWaitHelpNamesInboxWaitWhichWaitsPrintsAndMarksSeenInOneCall(t *testing.T) {
	t.Parallel()
	if !strings.Contains(helpHeads["wait"], "marks it seen: a2p2 inbox --wait SECONDS") {
		t.Fatalf("the help of wait: %q", helpHeads["wait"])
	}
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "inbox", "--as", "bob", "--wait", "30")
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "one call")
	r.finished(t)
	if r.err != nil || !strings.Contains(r.out, "one call") {
		t.Fatalf("%q %v", r.out, r.err)
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek"); err != nil || strings.Contains(out, "one call") {
		t.Fatalf("still unread: %q %v", out, err)
	}
}

// An older daemon would take all for a label and a short id for one it never
// showed.
func TestReplyAllAndShortSeenAreRefusedByAnOlderDaemonBeforeAnythingIsWritten(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v2/send", "/v2/seen":
				t.Errorf("it reached %s", r.URL.Path)
			case "/v2/register":
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, r)
				w.Header().Set("Content-Type", "application/json")
				body := strings.NewReplacer(localapi.FeatureReplyAll, "x", localapi.FeatureSeenShort, "y").Replace(rec.Body.String())
				w.WriteHeader(rec.Code)
				w.Write([]byte(body))
				return
			}
			h.ServeHTTP(w, r)
		})
	})
	registerBob(t, d)
	id := d.mailBob(t, "alice", "question")
	for _, args := range [][]string{{"reply", "--as", "bob", "--all", id, "x"}, {"seen", "--as", "bob", id[:12]}} {
		_, _, err := d.run(t, false, "", args[0], args[1:]...)
		if exitStatus(err) != 1 || !strings.Contains(err.Error(), "older than this command") {
			t.Fatalf("%v: %v", args, err)
		}
	}
}
