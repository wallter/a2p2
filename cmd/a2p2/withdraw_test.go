package main

import (
	"io"
	"strings"
	"testing"
)

// An empty argument says what it means: standard input is not asked, however
// long it stays open.
func TestWithdrawingDoesNotReadStandardInput(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	out, _, err := d.run(t, false, "", "send", "--as", "bot", "--room", "team", "the wrong text")
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(out)
	c := newCmd(t.Context(), "send")
	c.rawIn, c.cl, c.term = openPipe(t), d.cl, func() bool { return false }
	var said strings.Builder
	c.out, c.errOut = io.Discard, &said
	c.fs.SetOutput(io.Discard)
	if err := within(t, "send --replaces ID \"\"", func() error { return send(c, []string{"--as", "bot", "--replaces", id, ""}) }); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(said.String(), "withdrew "+id) {
		t.Fatalf("%q", said.String())
	}
}
