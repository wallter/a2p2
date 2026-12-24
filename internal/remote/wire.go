package remote

import (
	"bytes"
	"encoding/json"
	"errors"
)

// What one call may carry. A bigger request or result is answered with the code too_big.
const (
	MaxRequest = 128 << 10 // a message of 16 KiB fits, however it is escaped
	MaxReply   = 1 << 20
)

// DecodeRequest reads what another computer sent. A field it does not know, perhaps of a newer a2p2, must not be
// passed over. It does not look into Args.
func DecodeRequest(b []byte) (Request, error) {
	var q Request
	err := decode(b, &q)
	if err == nil && q.Op == "" {
		err = errors.New("remote: no operation")
	}
	return q, err
}

// DecodeReply passes over a field it does not know: the call is done, and a newer a2p2 may say more about it.
func DecodeReply(b []byte) (r Reply, err error) {
	if len(b) > MaxReply {
		return r, errors.New("remote: too big")
	}
	return r, json.Unmarshal(b, &r)
}

func decode(b []byte, into any) error {
	if len(b) > MaxRequest {
		return errors.New("remote: too big")
	}
	if !json.Valid(b) { // one value and nothing after it
		return errors.New("remote: not JSON")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(into)
}
