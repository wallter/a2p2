package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestSessionsPrintsOneEscapedLineForEach(t *testing.T) {
	d := newDaemonForCLISurface(t, nil, localapi.Info{Version: "t"}, func(_ *node.Rooms, o *node.SurfaceOpts) {
		o.Live = func(context.Context) (node.LiveSessions, error) {
			return node.LiveSessions{Sessions: []node.LiveSession{
				{Harness: "claude", ID: "1", Name: "fix\x1b[31m", State: node.SessionPermission, Doing: "permission prompt", Folder: "/w/a", Started: time.Now().Add(-2 * time.Hour)},
				{Harness: "codex", ID: "2", State: node.SessionIdle, Model: "m1"},
			}, Notes: []node.SessionNote{{Harness: "opencode", Text: "not running"}}}, nil
		}
	})
	out, _, err := d.run(t, false, "", "sessions")
	if err != nil {
		t.Fatal(err)
	}
	want := "claude    waiting: permission  fix\\u{1b}[31m (permission prompt, in /w/a, started 2h ago, cannot be written to: it has not used a2p2; tell it: take a name with a2p2 whoami)\n" +
		"codex     idle                 no name (m1, cannot be written to: it has not used a2p2; tell it: take a name with a2p2 whoami)\nopencode: not running\n"
	if out != want {
		t.Errorf("got  %q\nwant %q", out, want)
	}
	if out, _, err := d.run(t, false, "", "sessions", "--json"); err != nil || !strings.Contains(out, `"why_not":"it has not used a2p2;`) || !strings.Contains(out, `"notes":[{"harness":"opencode"`) {
		t.Errorf("%s %v", out, err)
	}
	if _, _, err := d.run(t, false, "", "sessions", "x"); err == nil {
		t.Error("took an argument")
	}
}
