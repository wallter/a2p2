package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

var threadCallHint = regexp.MustCompile(`left out[^\n]*: run a2p2 ([^)]*)\)`)

func longThreadForCLI(t *testing.T, d *daemonForCLI, n int) (ids []string) {
	t.Helper()
	alice, err := d.s.Register(t.Context(), "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	registerBob(t, d)
	for i := range n {
		in := node.SendInput{Agent: alice.ID, Text: fmt.Sprintf("reply%03d %s", i, strings.Repeat("b", 2000)), To: []string{"bob"}}
		if i == 0 {
			// Every reply quotes the first words of the root.
			in.Text = "kickoff " + strings.Repeat("b", 2000)
		} else {
			in.ReplyTo = ids[0]
		}
		r, err := d.s.Send(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	return ids
}

var replyMark = regexp.MustCompile(`reply(\d{3}) `)

func repliesIn(out string) (got []string) {
	for _, m := range replyMark.FindAllStringSubmatch(out, -1) {
		got = append(got, m[1])
	}
	return got
}

func TestAnAgentsThreadViewShowsTheEndsAndTheCommandsReadTheRest(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	ids := longThreadForCLI(t, d, 40)
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--thread", ids[0][:12])
	if err != nil {
		t.Fatal(err)
	}
	first := repliesIn(out)
	if len(out) > 2*node.DefaultInboxBytes || len(first) < 2 || !strings.Contains(out, "kickoff b") || first[len(first)-1] != "039" {
		t.Fatalf("%d bytes, messages %v", len(out), first)
	}
	var middle []string
	for next := out; ; {
		m := threadCallHint.FindStringSubmatch(next)
		if m == nil {
			break
		}
		args := strings.Fields(m[1])
		if next, _, err = d.run(t, false, "", args[0], args[1:]...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if len(middle) > 100 {
			t.Fatal("the commands never end")
		}
		middle = append(middle, repliesIn(next)...)
	}
	all := append(middle, first...)
	if len(all) != len(ids)-1 {
		t.Fatalf("got %d of %d: %v", len(all), len(ids), all)
	}
	for i, n := range all {
		if n != fmt.Sprintf("%03d", i+1) {
			t.Fatalf("out of order at %d: %v", i, all)
		}
	}

	j, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--thread", ids[0][:12], "--json")
	if err != nil {
		t.Fatal(err)
	}
	var p localapi.Entries
	if err := json.Unmarshal([]byte(j), &p); err != nil || p.Gap == nil || !p.More || p.Gap.Omitted != len(ids)-len(p.Entries) {
		t.Fatalf("json: %v %+v of %d", err, p.Gap, len(p.Entries))
	}

	for _, args := range [][]string{
		{"--thread", ids[0][:12], "--max-bytes", "0"},
		{"--thread", ids[0][:12], "--after", ids[0][:12]},
	} {
		whole, _, err := d.run(t, false, "", "inbox", append([]string{"--as", "bob"}, args...)...)
		if err != nil || len(repliesIn(whole)) != len(ids)-1 {
			t.Fatalf("%v: %d messages, %v", args, len(repliesIn(whole)), err)
		}
	}
	person, _, err := d.run(t, true, "", "inbox", "--thread", ids[0][:12])
	if err != nil || len(repliesIn(person)) != len(ids)-1 {
		t.Fatalf("the person reads the whole thread: %d messages, %v", len(repliesIn(person)), err)
	}
}
