package main

import "testing"

// TestARefusalsCommandLineCannotCarryShellSyntax: the command line a
// refusal asks the person to run is pasted into a shell, and its words can
// come from the caller, so each word that is not plain is single-quoted.
func TestARefusalsCommandLineCannotCarryShellSyntax(t *testing.T) {
	for _, c := range []struct {
		words []string
		want  string
	}{
		{[]string{"a2p2", "confirm", "r_12ab"}, "a2p2 confirm r_12ab"},
		{[]string{"a2p2", "room", "leave", "x; rm -rf ~"}, "a2p2 room leave 'x; rm -rf ~'"},
		{[]string{"a2p2", "confirm", "$(id)"}, "a2p2 confirm '$(id)'"},
		{[]string{"a2p2", "room", "leave", "it's"}, `a2p2 room leave 'it'\''s'`},
		{[]string{"a2p2", "room", "leave", ""}, "a2p2 room leave ''"},
		{[]string{"a2p2", "room", "leave", "a\nb"}, "a2p2 room leave '...'"},
		{[]string{"a2p2", "net", "on", "192.168.1.2:7423", "--proxy", "http://p:8080"}, "a2p2 net on 192.168.1.2:7423 --proxy http://p:8080"},
	} {
		if got := shellLine(c.words); got != c.want {
			t.Errorf("%q: %s, want %s", c.words, got, c.want)
		}
	}
}
