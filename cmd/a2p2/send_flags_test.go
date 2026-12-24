package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

func TestSendReadsItsFlagsAfterTheTextAndLeavesOtherDashesAsText(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	d.mailOf(t, "bob")
	d.mailOf(t, "carol")
	args := []string{"--as", "alice", "hello", "--to", "bob,carol", "use", "-x", "--room=team", "now - and", "a --flag inside", "--", "--to", "dave"}
	out, serr, err := d.run(t, false, "", "send", args...)
	if err != nil {
		t.Fatalf("%v %s", err, serr)
	}
	for _, a := range []string{"bob", "carol"} {
		es := d.mailOf(t, a)
		if len(es) != 1 || es[0].Text != "hello use -x now - and a --flag inside --to dave" || !strings.HasPrefix(es[0].ID, strings.TrimSpace(out)) {
			t.Fatalf("%s has %+v", a, es)
		}
	}
}

func TestSendAndReplyRefuseWhatLooksLikeAFlagInTheirText(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	id := d.mailBob(t, "alice", "question")
	for _, args := range [][]string{
		{"reply", "--as", "bob", id, "--body", "ok"},
		{"reply", "--as", "bob", id, "ok", "--body=ok"},
		{"reply", "--as", "bob", "-m", "ok", id},
		{"send", "--as", "bob", "--body", "ok"},
		{"send", "--as", "bob", "ok", "-m"},
	} {
		_, _, err := d.run(t, false, "", args[0], args[1:]...)
		if exitCode(err) != 2 || !strings.Contains(err.Error(), "put -- before text") {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if _, serr, err := d.run(t, false, "", "reply", "--as", "bob", id, "--", "--body is a flag"); err != nil {
		t.Fatalf("%v %s", err, serr)
	}
}

func TestSendRefusesATextThatBeginsWithARoomName(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	_, _, err := d.run(t, false, "", "send", "--as", "alice", "team", "the build is green")
	if exitCode(err) != 2 || !strings.Contains(err.Error(), "--room team") {
		t.Fatalf("%v", err)
	}
	_, _, err = d.run(t, false, "", "send", "--as", "alice", "local", "green")
	if exitCode(err) != 2 || !strings.Contains(err.Error(), "--room local") {
		t.Fatalf("local is a room too: %v", err)
	}
	for _, args := range [][]string{{"team the build is green"}, {"the", "team", "is", "green"}, {"--room", "team", "team", "green"}} {
		if _, serr, err := d.run(t, false, "", "send", append([]string{"--as", "alice"}, args...)...); err != nil {
			t.Fatalf("%v: %v %s", args, err, serr)
		}
	}
}

func TestANameInTheTextOfASendOrReplyIsAnAddressee(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	d.mailOf(t, "bob")
	d.mailOf(t, "carol")
	_, serr, err := d.run(t, false, "", "send", "--as", "alice", "--room", "team", "@bob look, @nobody too")
	if err != nil || !strings.Contains(serr, "Named in the text: bob@") || !strings.Contains(serr, "Nobody in this room is called @nobody.") {
		t.Fatalf("%v %q", err, serr)
	}
	es := d.mailOf(t, "bob")
	if len(es) != 1 || !es[0].OnlyYou {
		t.Fatalf("%+v", es)
	}
	if _, serr, err = d.run(t, false, "", "reply", "--as", "bob", es[0].ID, "done, @carol next"); err != nil || !strings.Contains(serr, "Named in the text: carol@") {
		t.Fatalf("%v %q", err, serr)
	}
	if es := d.mailOf(t, "carol"); len(es) != 1 || !slices.ContainsFunc(es[0].To, func(a core.Addressee) bool { return a.Agent == "alice" }) {
		t.Fatalf("%+v", es)
	}
}

// mailOf registers an agent and reads its mail, which stays unread.
func (d *daemonForCLI) mailOf(t *testing.T, label string) []node.Entry {
	t.Helper()
	ag, err := d.s.Register(t.Context(), "test", label, "/w/"+label)
	if err != nil {
		t.Fatal(err)
	}
	v, err := d.s.Inbox(t.Context(), ag.ID, "", node.InboxOpts{})
	if err != nil {
		t.Fatal(err)
	}
	return v.Entries
}
