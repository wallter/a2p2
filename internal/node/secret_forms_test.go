package node

import (
	"bytes"
	"encoding/json"
	"strconv"
	"testing"
)

func TestSecretFormsHoldTheJSONAndQuotedEscapesOfASecretWithQuotesBackslashesAndNewlines(t *testing.T) {
	t.Parallel()
	secret := []byte("pa\"ss\\w<o>&rd\nline2\ttab")
	printed := map[string]string{}
	j, _ := json.Marshal(string(secret))
	printed["json"] = string(j[1 : len(j)-1])
	q := strconv.Quote(string(secret))
	printed["quote"] = q[1 : len(q)-1]
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(string(secret))
	printed["json no html escape"] = string(bytes.TrimSpace(buf.Bytes())[1 : len(bytes.TrimSpace(buf.Bytes()))-1])
	for name, p := range printed {
		if !textHoldsSecret(`{"token":"`+p+`"}`, secret) {
			t.Errorf("%s form %q is not matched", name, p)
		}
	}
}
