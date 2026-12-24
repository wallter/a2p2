package remote

import "testing"

func TestARequestWithAFieldOrShapeNotKnownIsRefused(t *testing.T) {
	t.Parallel()
	for _, body := range []string{``, `{}`, `null`, `{"op":"x","from":"me"}`, `{"op":"x"}{}`, `{"op":"x"}}`, `[]`, `{"op":1}`} {
		if q, err := DecodeRequest([]byte(body)); err == nil {
			t.Errorf("%q: %+v", body, q)
		}
	}
	if q, err := DecodeRequest([]byte(`{"op":"x","args":{"n":0,"room":null},"key":"k"}`)); err != nil || q.Op != "x" || q.Key != "k" {
		t.Errorf("%+v %v", q, err)
	}
}
