package node

import (
	"bytes"
	"encoding/base64"
	"net/url"
	"slices"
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
