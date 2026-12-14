package localapi

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// TestSendClientRefThroughTheLocalAPI: over the socket, a send repeated
// with its client_ref answers the first id with "already": true; the same
// key with other text is invalid_request; a send with files takes no key;
// status lists send_client_ref (D90).
// Requirements: D3, A1
func TestSendClientRefThroughTheLocalAPI(t *testing.T) {
	a, _ := newPair(t)
	bot := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bot"}).ID
	req := SendReq{Agent: bot, Text: "answer", ClientRef: "slack:T1:C1:1.0:answer"}
	first := call[SendResp](t, a.c, "send", req)
	var raw map[string]any
	if err := a.c.Call(context.Background(), "send", req, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["id"] != first.ID || raw["already"] != true || first.Already {
		t.Fatalf("first %+v, repeat %v", first, raw)
	}
	req.Text = "another answer"
	err := a.c.Call(context.Background(), "send", req, nil)
	var ae *Error
	if !errors.As(err, &ae) || ae.Code != node.ErrorInvalid || !strings.Contains(ae.Msg, "client_ref is already used") {
		t.Fatalf("other text under the key: %v", err)
	}
	err = a.c.Call(context.Background(), "send", SendReq{Agent: bot, Text: "f", Files: []string{"/nonexistent"}, ClientRef: "f1"}, nil)
	if !errors.As(err, &ae) || ae.Code != node.ErrorInvalid {
		t.Fatalf("files with a key: %v", err)
	}
	if st := call[Status](t, a.c, "status", Empty{}); !slices.Contains(st.Features, FeatureSendClientRef) || !slices.Contains(st.Features, FeatureAgentStatus) {
		t.Fatalf("features %v", st.Features)
	}
}
