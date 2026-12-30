package main

import (
	"context"
	"strings"
	"testing"
)

func TestFilesHelpIsDiscoverableAndUsesExistingCommands(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())
	for _, help := range []string{shortUsage, usage} {
		if !strings.Contains(help, "a2p2 help files") {
			t.Error("help does not link to the files topic")
		}
	}
	out := stdoutOf(t, func() {
		if err := run(context.Background(), "help", []string{"files"}); err != nil {
			t.Error(err)
		}
	})
	for _, want := range []string{"a2p2 send --room ROOM --file", "a2p2 fetch", "a2p2 status --all",
		"a2p2 room files ROOM carry", "a2p2 confirm ID --decline", "automatic cleanup"} {
		if !strings.Contains(out, want) {
			t.Errorf("files help is missing %q", want)
		}
	}
}
