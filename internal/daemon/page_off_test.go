package daemon

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestTheDaemonRunsWhenThePageCannotListen(t *testing.T) {
	if testing.Short() {
		t.Skip("starts daemons")
	}
	const why = "listen tcp 127.0.0.1:0: bind: permission denied"
	logs := captureLog(t)
	m := newMachineWith(t, "a", func(home string) {
		if err := SaveConfig(home, Config{Name: "a", UI: "127.0.0.1:7422"}); err != nil {
			t.Fatal(err)
		}
	})
	m.stop()
	m.uiListen = func(string) (net.Listener, error) { return nil, errors.New(why) }
	m.start()

	log := logs.String()
	if n := strings.Count(log, "the page is off"); n != 1 {
		t.Fatalf("the log says the page is off %d times, not once:\n%s", n, log)
	}
	if !strings.Contains(log, "127.0.0.1:7422") || !strings.Contains(log, why) {
		t.Fatalf("the log does not say what was wanted and why:\n%s", log)
	}

	err := m.c.Call(context.Background(), "ui", localapi.Empty{}, nil)
	var e *localapi.Error
	if !errors.As(err, &e) || !e.User || e.Code != node.ErrorNotFound ||
		!strings.Contains(e.Msg, "the page could not be opened") || !strings.Contains(e.Msg, why) {
		t.Fatalf("ui: %v", err)
	}
	if st := call[localapi.Status](m, "status", localapi.Empty{}); st.UIFault != why {
		t.Fatalf("status: UIFault = %q", st.UIFault)
	}

	call[localapi.Room](m, "room/create", localapi.RoomReq{Room: "team"})
	ann, bea := m.agent("ann"), m.agent("bea")
	msg := call[localapi.SendResp](m, "send", localapi.SendReq{Agent: ann, Room: "team", Text: "works without the page", To: []string{bea}})
	if es := inboxWait(m, bea); len(es) != 1 || es[0].ID != msg.ID {
		t.Fatalf("bea's inbox = %+v", es)
	}

	m.setNet(node.NetworkOn)
	if err := m.c.Call(context.Background(), "ui", localapi.Empty{}, nil); err == nil ||
		!strings.Contains(err.Error(), why) {
		t.Fatalf("ui after the networking decision: %v", err)
	}
	if st := call[localapi.Status](m, "status", localapi.Empty{}); st.UIFault != why {
		t.Fatalf("status after the networking decision: %q", st.UIFault)
	}
	call[localapi.SendResp](m, "send", localapi.SendReq{Agent: ann, Room: "team", Text: "still works", To: []string{bea}})
	if es := inboxWait(m, bea); len(es) != 1 || es[0].Text != "still works" {
		t.Fatalf("bea's inbox after the networking decision = %+v", es)
	}

	m.stop()
}
