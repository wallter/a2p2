package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestDoctorShowsTheNewestWaitingThingsAsShortLines(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	for i := range waitingShown + 3 {
		text := fmt.Sprintf("question %d %s\nand a second line", i, strings.Repeat("x", 100))
		if _, _, err := d.run(t, false, "", "send", "--as", "bot", "--room", "team", "--to", "human", text); err != nil {
			t.Fatal(err)
		}
	}
	out, _, err := d.run(t, false, "", "doctor", "--wait", "0")
	if err != nil || strings.Count(out, "waiting: question") != waitingShown+3 || strings.Contains(out, "second line") {
		t.Fatalf("all: %v\n%s", err, out)
	}
	for _, line := range strings.Split(out, "\n") {
		if len(line) > 200 || strings.Contains(line, "r_") {
			t.Errorf("long, or with a room id: %q", line)
		}
	}
	out, _, _ = d.run(t, false, "", "doctor")
	if strings.Count(out, "waiting: question") != waitingShown || !strings.Contains(out, "question 7 ") || strings.Contains(out, "question 2 ") ||
		!strings.Contains(out, "3 more; list all with a2p2 doctor --wait 0") || !strings.Contains(out, "8 thing(s)") {
		t.Fatalf("checks:\n%s", out)
	}
	_, fix, _ := strings.Cut(out, "answer with a2p2 ")
	args := strings.Fields(strings.SplitN(fix, "\n", 2)[0]) // send --room team --reply-to ID TEXT
	if len(args) != 6 || args[2] != "team" {
		t.Fatalf("command %q", args)
	}
	args[5] = "yes"
	if _, _, err := d.run(t, false, "", args[0], append([]string{"--person"}, args[1:]...)...); err != nil {
		t.Fatal(err)
	}
	if out, _, _ = d.run(t, false, "", "doctor"); !strings.Contains(out, "7 thing(s)") {
		t.Fatalf("after the answer:\n%s", out)
	}
	out, _, _ = d.run(t, false, "", "doctor", "--json")
	if strings.Count(out, "waiting: question") != 7 || !strings.Contains(out, "and a second line") {
		t.Fatalf("json:\n%s", out)
	}
}

func TestDoctorPrintsFailedChecksLastAndNamesThem(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	c := newCmd(t.Context(), "doctor")
	err := c.printChecks(&out, []harness.Check{{Name: "first", Info: "broken", Fix: "mend"}, {Name: "second", OK: true}, {Name: "third", Info: "broken"}}, "")
	if err == nil || err.Error() != "2 check(s) failed: first, third" {
		t.Fatal(err)
	}
	if got := out.String(); strings.Index(got, "second") > strings.Index(got, "first") || strings.Index(got, "first") > strings.Index(got, "third") {
		t.Fatalf("order:\n%s", got)
	}
}

// allow dismiss without an id clears every notice, also those not shown.
func TestAWaitingPermissionNamesTheOneNoticeThatItsCommandDismisses(t *testing.T) {
	t.Parallel()
	a := localapi.Alert{Kind: node.AlertPermission, ID: "p_" + strings.Repeat("ab", 16), Text: "used"}
	for _, full := range []bool{false, true} {
		if got := alertCheck(a, "", full).Fix; !strings.HasSuffix(got, "a2p2 allow dismiss "+a.ID) {
			t.Errorf("full %v: %q", full, got)
		}
	}
	q := localapi.Alert{Kind: node.AlertRequest, ID: "q_" + strings.Repeat("cd", 16), Text: "add"}
	if got := alertCheck(q, "", true).Fix; !strings.HasSuffix(got, q.ID) {
		t.Errorf("--json without the whole id: %q", got)
	}
}
