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
	err := decode(b, MaxRequest, &q)
	if err == nil && q.Op == "" {
		err = errors.New("remote: no operation")
	}
	return q, err
}

func DecodeReply(b []byte) (Reply, error) {
	var r Reply
	return r, decode(b, MaxReply, &r)
}

func decode(b []byte, most int, into any) error {
	if len(b) > most {
		return errors.New("remote: too big")
	}
	if !json.Valid(b) { // one value and nothing after it
		return errors.New("remote: not JSON")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(into)
}
