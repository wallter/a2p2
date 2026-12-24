package main

import (
	"errors"
	"testing"
)

func TestAGuessedFlagNamesWhatToRunInstead(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"inbox", []string{"--unread"}, flagHints["inbox -unread"]},
		{"history", []string{"--last", "5"}, "give the number with -n N"},
		{"inbox", []string{"--wait", "5"}, flagHints["inbox -wait"]},
		{"wait", []string{"--not-from", "x"}, notFlagsGone},
		{"send", []string{"--body", "hi"}, textIsAnArgument},
		{"reply", []string{"-m", "x", "hi"}, textIsAnArgument},
		{"history", []string{"--all-rooms"}, "unknown flag --all-rooms; a2p2 history -h lists its flags"},
		// Flags of another command are unknown here.
		{"doctor", []string{"--person"}, "unknown flag -person; a2p2 doctor -h lists its flags"},
	} {
		err := run(t.Context(), tc.name, append([]string{}, tc.args...))
		if !errors.Is(err, errUsage) {
			t.Errorf("%s %v: %v, want a usage error", tc.name, tc.args, err)
		} else if tc.name != "doctor" && errorText(err) != tc.want {
			t.Errorf("%s %v: %q, want %q", tc.name, tc.args, errorText(err), tc.want)
		}
	}
}
