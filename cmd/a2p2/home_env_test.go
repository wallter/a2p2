package main

import (
	"context"
	"strings"
	"testing"
)

func TestACommandWithARelativeA2P2HomeIsRefusedBeforeItStartsAnything(t *testing.T) {
	t.Setenv("A2P2_HOME", "relative/dir")
	err := run(context.Background(), "status", nil)
	if err == nil || !strings.Contains(err.Error(), "A2P2_HOME must be an absolute path") {
		t.Fatalf("got %v", err)
	}
}
