package main

import (
	"strings"
	"testing"
)

func TestTheCLISaysThatARoomPostWithoutEveryoneMissesDefaultAgents(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	const hint = "start it with @everyone"
	if _, err := d.s.Register(t.Context(), "test", "quiet-one", "/w/q"); err != nil { // at level addressed
		t.Fatal(err)
	}
	for _, x := range []struct {
		args []string
		want bool
	}{
		{[]string{"--room", "team", "room-wide"}, true},
		{[]string{"--room", "team", "@everyone look"}, false},
		{[]string{"--room", "team", "--to", "human", "for you"}, false},
	} {
		out, said, err := d.run(t, false, "", "send", append([]string{"--as", "bot"}, x.args...)...)
		if err != nil || strings.Contains(said, hint) != x.want || strings.Contains(out, hint) {
			t.Fatalf("%v: %q %q %v", x.args, out, said, err)
		}
	}
}
