package localapi

import (
	"encoding/json"
	"testing"
)

func TestAllowSecretTravelsFromTheRequestToTheSendInput(t *testing.T) {
	t.Parallel()
	for _, allow := range []bool{false, true} {
		raw, err := json.Marshal(SendReq{Agent: "a", Text: "hi", AllowSecret: allow})
		if err != nil {
			t.Fatal(err)
		}
		var in incomingSend
		if err := json.Unmarshal(raw, &in); err != nil {
			t.Fatal(err)
		}
		got, err := in.input()
		if err != nil || got.AllowSecret != allow {
			t.Fatalf("allow %v: input %+v, %v", allow, got, err)
		}
	}
}
