package localapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWriteJSONClearsSecretTakeRespBuffer(t *testing.T) {
	t.Parallel()
	want := []byte("top-secret-api-key-value")
	buf := bytes.Clone(want)
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, SecretTakeResp{Data: buf})
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want 200", rec.Code)
	}
	var got SecretTakeResp
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if !bytes.Equal(got.Data, want) {
		t.Fatalf("decoded secret mismatch: got=%q want=%q", got.Data, want)
	}
	for i, b := range buf {
		if b != 0 {
			t.Fatalf("SecretTakeResp.Data[%d] was not zeroed after writeJSON: got %#x", i, b)
		}
	}
}
