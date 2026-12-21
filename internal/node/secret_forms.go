package node

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
)

func SecretForms(secret []byte) [][]byte {
	raw := string(secret)
	cands := []string{
		raw,
		base64.StdEncoding.EncodeToString(secret),
		base64.RawStdEncoding.EncodeToString(secret),
		base64.URLEncoding.EncodeToString(secret),
		base64.RawURLEncoding.EncodeToString(secret),
		url.QueryEscape(raw),
		url.PathEscape(raw),
		jsonInner(raw, true),
		jsonInner(raw, false),
		quotedInner(raw),
	}
	var out [][]byte
	seen := map[string]bool{}
	for _, c := range cands {
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, []byte(c))
		}
	}
	slices.SortStableFunc(out, func(a, b []byte) int { return len(b) - len(a) })
	return out
}

func quotedInner(raw string) string {
	q := strconv.Quote(raw)
	return q[1 : len(q)-1]
}

func jsonInner(raw string, escapeHTML bool) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(escapeHTML)
	if enc.Encode(raw) != nil {
		return ""
	}
	out := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	return string(out[1 : len(out)-1])
}

func textHoldsSecret(text string, secret []byte) bool {
	forms := SecretForms(secret)
	defer func() {
		for _, f := range forms {
			clear(f)
		}
	}()
	t := []byte(text)
	return slices.ContainsFunc(forms, func(f []byte) bool { return bytes.Contains(t, f) })
}
