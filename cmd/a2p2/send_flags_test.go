package main

import (
	"flag"
	"slices"
	"testing"
)

func TestSendReadsItsFlagsAfterTheTextAndLeavesOtherDashesAsText(t *testing.T) {
	t.Parallel()
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	room := fs.String("room", "", "")
	ask := fs.Bool("ask-handled", false, "")
	var to multi
	fs.Var(&to, "to", "")
	args := []string{"hello", "--to", "bob", "use", "-x", "--room=team", "--ask-handled", "now", "--", "--to", "carol"}
	if err := fs.Parse(knownFlagsFirst(fs, args)); err != nil {
		t.Fatal(err)
	}
	if want := []string{"hello", "use", "-x", "now", "--to", "carol"}; !slices.Equal(fs.Args(), want) {
		t.Fatalf("text %q, want %q", fs.Args(), want)
	}
	if !slices.Equal([]string(to), []string{"bob"}) || *room != "team" || !*ask {
		t.Fatalf("to %q room %q ask %v", to, *room, *ask)
	}
}
