package wire

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

var (
	oldResponseFields = []string{"v", "same", "authors", "digests", "sum", "log", "page", "more", "peers"}
	oldResponseShape  = shape{"v": nil, "same": nil, "authors": nil, "digests": shape{"*": nil}, "sum": nil,
		"detail": detailShape, "log": logShape, "page": recordsShape, "more": nil,
		"peers": shape{"[]": shape{"node": nil, "addrs": nil, "seen": nil}}}
)

func TestAnOldVersionPullerIgnoresWant(t *testing.T) {
	t.Parallel()
	resp := PullResponse{V: PullVersion, Same: true, Log: PullLog{Heads: []string{strings.Repeat("a", 32)}},
		Want: []PullWant{{M: strings.Repeat("1", 64), V: strings.Repeat("2", 64), H: strings.Repeat("3", 96)}}}
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(`"want":[`)) {
		t.Fatalf("no want in %s", b)
	}
	if !strictPull(b, oldResponseFields, oldResponseShape) {
		t.Fatalf("the 0.1.0 decoder refuses an answer with want: %s", b)
	}
	var old struct {
		V    int     `json:"v"`
		Same bool    `json:"same"`
		Log  PullLog `json:"log"`
	}
	if err := json.Unmarshal(b, &old); err != nil || !old.Same {
		t.Fatalf("%+v %v", old, err)
	}

	got, err := DecodePullResponse(b)
	if err != nil || len(got.Want) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
}
