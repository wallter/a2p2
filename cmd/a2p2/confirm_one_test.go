package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// confirm asks at once when one request waits and a person is at the
// terminal; with two, or with nobody there, it only lists them.
func TestConfirmAsksAtOnceAboutASingleRequest(t *testing.T) {
	d := newDaemonForCLI(t)
	if _, err := d.s.AskBeforeFiles(t.Context(), "team", true); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(p, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	send := func() {
		t.Helper()
		if _, _, err := d.run(t, true, "", "send", "--room", "team", "--file", p, "x"); err != nil {
			t.Fatal(err)
		}
	}
	waiting := func(n int) {
		t.Helper()
		if qs, err := d.s.Waiting(t.Context()); err != nil || len(qs) != n {
			t.Fatalf("%d requests wait, want %d (%v)", len(qs), n, err)
		}
	}
	send()
	for _, at := range []bool{false, true} { // listed without a person; a person's no decides nothing
		out, serr, err := d.run(t, at, "no\n", "confirm")
		if asked := strings.Contains(serr, "Type yes"); asked != at || (err != nil) != at || at && out != "" {
			t.Fatalf("at a terminal %v: out %q, stderr %q, err %v", at, out, serr, err)
		}
		waiting(1)
	}
	send()
	if out, serr, err := d.run(t, true, "yes\n", "confirm"); err != nil || strings.Contains(serr, "Type yes") || strings.Count(out, "Request q_") != 2 {
		t.Fatalf("two requests: out %q, stderr %q, err %v", out, serr, err)
	}
	waiting(2)
	qs, _ := d.s.Waiting(t.Context())
	if _, _, err := d.run(t, true, "yes\n", "confirm", qs[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, true, "yes\n", "confirm", "--decline"); err != nil {
		t.Fatal(err)
	}
	waiting(0)
}
