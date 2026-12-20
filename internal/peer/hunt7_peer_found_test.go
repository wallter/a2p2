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

func TestDialBackChecksMembershipBeforeTheBodySize(t *testing.T) {
	t.Parallel()
	a, b := newPM(t, "a", true), newPM(t, "b", true)
	group(t, a, b)
	addr := serve(t, a.id, dbH{a.h, loopbackDialBack(a)}, nil)
	s := newPM(t, "s", false)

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

	good := []byte(`{"v":3,"addrs":["203.0.113.9:7423"]}`)
	if st, body := post(s.id, good); st != http.StatusForbidden {
		t.Fatalf("non-member, request within the limit: status %d body %q, want 403", st, body)
	}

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

	st, body = post(s.id, []byte("not json"))
	if st != http.StatusForbidden {
		t.Fatalf("non-member, malformed request: status %d body %q, want 403 not_member", st, body)
	}

	if st, body := post(b.id, over); st != http.StatusRequestEntityTooLarge {
		t.Fatalf("member, request over the limit: status %d body %q, want 413", st, body)
	}
}

func TestDialBackRefusesAStrangerWithoutReadingTheBody(t *testing.T) {
	t.Parallel()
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
