package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestAckTakesSeveralIDsAndReportsEach(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

func TestAckStopsWhenTheDaemonFailsAndKeepsEarlierRefusals(t *testing.T) {
	t.Parallel()
	for _, failure := range []error{
		&localapi.Error{Msg: "database is broken", Code: node.ErrorInternal},
		&localapi.Error{Msg: "no daemon", Code: node.ErrorUnavailable, Retryable: true},
		errors.New("connection lost"),
	} {
		var asked []string
		var out strings.Builder
		err := ackIDs([]string{"aaaa", "bbbb", "cccc"}, true, &out, func(id string) (localapi.AckResp, error) {
			asked = append(asked, id)
			if id == "aaaa" {
				return localapi.AckResp{}, &localapi.Error{Msg: "no such message", Code: node.ErrorNotFound, User: true}
			}
			return localapi.AckResp{}, failure
		})
		if want := "aaaa: no such message; bbbb: " + failure.Error(); err == nil || err.Error() != want {
			t.Errorf("error %v, want %q", err, want)
		}
		if localapi.RefusalOf(err).Code != localapi.RefusalOf(failure).Code {
			t.Errorf("%v: code %q", failure, localapi.RefusalOf(err).Code)
		}
		if len(asked) != 2 {
			t.Errorf("%v: asked %v, want a stop at the failure", failure, asked)
		}
		if !strings.Contains(out.String(), `"id":"aaaa","error":"no such message","code":"`+node.ErrorNotFound+`"`) {
			t.Errorf("the refusal has no line: %s", out.String())
		}
	}
}
