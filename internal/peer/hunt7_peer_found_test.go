package peer

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

// TestHuntDialBackChecksMembershipBeforeTheBodySize: PROTOCOL 4.7
// (docs/protocol/04b-server.md, "Responder, in order") orders the
// responder's checks: "1. The asker is the TLS peer key. It must be a
// member now of a room the responder holds; otherwise 403 not_member ...
// 2. Declared size ≤ 4 KiB before the body is read (413 too_large); strict
// JSON and the limits above (400 bad_request)." dialBackRoute
// (internal/peer/dialback.go:43) does the reverse: it refuses an oversized
// or malformed body 413/400 before the membership check inside h.DialBack
// (dialback.go:65, answered by node.DialBackServer.DialBack with 403
// not_member) ever runs, so a machine in no room the responder holds is
// told too_large or bad_request where the protocol promises not_member.
func TestDialBackChecksMembershipBeforeTheBodySize(t *testing.T) {
	a, b := newPM(t, "a", true), newPM(t, "b", true)
	group(t, a, b) // a holds a room; b is a member of it
	addr := serve(t, a.id, dbH{a.h, loopbackDialBack(a)}, nil)
	s := newPM(t, "s", false) // a key in no room a holds

	post := func(from *Identity, body []byte) (int, []byte) {
		t.Helper()
		c := linkClient(t, from, true)
		req, err := http.NewRequestWithContext(bg, http.MethodPost,
			"https://"+addr+pathDialBackV3, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatalf("dial-back request from %s: %v", from.NodeID(), err)
		}
		defer resp.Body.Close()
		if resp.ProtoMajor != 2 {
			t.Fatalf("dial-back over %s, want HTTP/2", resp.Proto)
		}
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}

	// The control: the same stranger with a well-formed request within the
	// limit is refused 403 not_member, as PROTOCOL 4.7 step 1 says.
	good := []byte(`{"v":3,"addrs":["203.0.113.9:7423"]}`)
	if st, body := post(s.id, good); st != http.StatusForbidden {
		t.Fatalf("non-member, request within the limit: status %d body %q, want 403", st, body)
	}

	// A strictly valid body padded past the 4 KiB declared limit: step 1
	// (membership) comes before step 2 (size), so a non-member must be
	// refused 403 not_member, not 413 too_large.
	over := append(append([]byte{}, good...), strings.Repeat(" ", int(node.MaxDialBackBody))...)
	if int64(len(over)) <= node.MaxDialBackBody {
		t.Fatalf("test bug: body is %d bytes, want more than %d", len(over), node.MaxDialBackBody)
	}
	st, body := post(s.id, over)
	if st != http.StatusForbidden {
		t.Fatalf("non-member, request over the 4 KiB limit: status %d body %q, "+
			"want 403 not_member (PROTOCOL 4.7 step 1 before step 2)", st, body)
	}
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil || e.Error != node.CodeNotMember {
		t.Fatalf("non-member, request over the limit: body %q, want the 403 not_member body of 4.5", body)
	}

	// The same order for a malformed body within the limit: 400 bad_request
	// (step 2) comes before the membership check too.
	st, body = post(s.id, []byte("not json"))
	if st != http.StatusForbidden {
		t.Fatalf("non-member, malformed request: status %d body %q, want 403 not_member", st, body)
	}

	// A member is not affected by the order: its oversized request is
	// refused 413 too_large, as step 2 says.
	if st, body := post(b.id, over); st != http.StatusRequestEntityTooLarge {
		t.Fatalf("member, request over the limit: status %d body %q, want 413", st, body)
	}
}

// The route refuses a stranger before it reads a byte of the body: a
// body whose first read fails the test gets 403 not_member (review 14).
func TestDialBackRefusesAStrangerWithoutReadingTheBody(t *testing.T) {
	h := strangerOnly{}
	r := httptest.NewRequest(http.MethodPost, pathDialBackV3, unreadBody{t})
	w := httptest.NewRecorder()
	dialBackRoute(h).ServeHTTP(w, r)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), node.CodeNotMember) {
		t.Fatalf("status %d body %q", w.Code, w.Body.String())
	}
}

type strangerOnly struct{}

func (strangerOnly) MayAsk(string) *node.PullError {
	return &node.PullError{Status: http.StatusForbidden, Code: node.CodeNotMember}
}

func (strangerOnly) DialBack(context.Context, string, string, *node.DialBackRequest) (*node.DialBackResponse, *node.PullError) {
	panic("DialBack after a refusal")
}

type unreadBody struct{ t *testing.T }

func (b unreadBody) Read([]byte) (int, error) {
	b.t.Error("the body of a stranger's request was read")
	return 0, io.EOF
}
