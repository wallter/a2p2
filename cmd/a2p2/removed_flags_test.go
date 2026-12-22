package main

import (
	"errors"
	"strings"
	"testing"
)

func TestARemovedFlagNamesWhatReplacedIt(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())
	for _, tc := range []struct {
		name string
		args []string
		flag string
	}{
		{"inbox", []string{"--level", "all"}, "--level"},
		{"inbox", []string{"--level=none"}, "--level"},
		{"inbox", []string{"--levels"}, "--levels"},
		{"inbox", []string{"--all-rooms"}, "--all-rooms"},
		{"wait", []string{"--all-rooms"}, "--all-rooms"},
		{"wait", []string{"--notify"}, "--notify"},
	} {
		err := run(t.Context(), tc.name, append([]string{"--as", "bob"}, tc.args...))
		if !errors.Is(err, errUsage) || !strings.HasPrefix(errorText(err), tc.flag+" was removed: ") || tc.flag != "--notify" && !strings.Contains(errorText(err), "a2p2 level --as LABEL") {
			t.Errorf("%s %v: %v", tc.name, tc.args, err)
		}
	}
	if err := run(t.Context(), "history", []string{"--all-rooms"}); err == nil || !strings.HasPrefix(errorText(err), "unknown flag ") {
		t.Errorf("history --all-rooms: %v", err)
	}
}
