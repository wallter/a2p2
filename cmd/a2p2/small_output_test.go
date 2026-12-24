package main

import (
	"strings"
	"testing"
)

func TestStatusGivesFileSizesAsReadableSizesOnly(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	out, _, err := d.run(t, false, "", "status")
	if err != nil || !strings.Contains(out, "held of ") || strings.Contains(out, "bytes)") {
		t.Fatalf("%q %v", out, err)
	}
}
