package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestAckTakesSeveralIDsAndReportsEach(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	one := node.ShortID(d.mailBob(t, "alice", "one"))
	two := node.ShortID(d.mailBob(t, "alice", "two"))
	three := node.ShortID(d.mailBob(t, "alice", "three"))
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil {
		t.Fatal(err)
	}

	out, _, err := d.run(t, false, "", "ack", "--as", "bob", one, two)
	if err != nil || !strings.Contains(out, one+" handled, report ") || !strings.Contains(out, two+" handled, report ") {
		t.Fatalf("two ids: %q %v", out, err)
	}

	missing := strings.Repeat("0", node.MinIDPrefix)
	out, _, err = d.run(t, false, "", "ack", "--as", "bob", missing, three)
	if err == nil || localapi.RefusalOf(err).Code != node.ErrorNotFound || !strings.Contains(err.Error(), missing+": ") ||
		!strings.Contains(out, three+" handled, report ") {
		t.Fatalf("one refused id must not stop the others: %q %v", out, err)
	}

	out, _, err = d.run(t, false, "", "ack", "--as", "bob", "--json", one, two)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var got struct {
		ID      string `json:"id"`
		Handled string `json:"handled"`
		Already bool   `json:"already"`
	}
	if len(lines) != 2 || json.Unmarshal([]byte(lines[1]), &got) != nil || got.ID != two || got.Handled == "" || !got.Already {
		t.Fatalf("json: %q", out)
	}
}

func TestAckWithSeveralArgumentsRefusesANoteBeforeReportingAnything(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	id := node.ShortID(d.mailBob(t, "alice", "one"))
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil {
		t.Fatal(err)
	}
	for _, note := range []string{"done", "thanks, done", "beef"} {
		out, _, err := d.run(t, false, "", "ack", "--as", "bob", id, note)
		if err == nil || out != "" || !strings.Contains(err.Error(), "no note") {
			t.Errorf("%q: %q %v", note, out, err)
		}
	}
}
