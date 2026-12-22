package node

import (
	"strings"
	"testing"
)

func TestLooksSecretTextSeesKeysAndLeavesProse(t *testing.T) {
	t.Parallel()
	pemBody := strings.Repeat("A1b2", 20)
	for name, tc := range map[string]struct {
		text string
		want bool
	}{
		"a full github token":         {"token is ghp_" + strings.Repeat("a1B2", 9), true},
		"an aws key id":               {"id AKIA" + strings.Repeat("Q7", 8) + " ok", true},
		"an anthropic style key":      {"key=sk-ant-" + strings.Repeat("x9_", 12), true},
		"a pem block":                 {"-----BEGIN OPENSSH PRIVATE KEY-----\n" + pemBody + "\n-----END OPENSSH PRIVATE KEY-----", true},
		"a pgp block with headers":    {"-----BEGIN PGP PRIVATE KEY BLOCK-----\nVersion: x\n\n" + pemBody + "\n", true},
		"a stripe key":                {"sk_live_" + strings.Repeat("a1B2", 6), true},
		"an identity file":            {"a2p2 identity v3\n" + strings.Repeat("0f", 32) + "\n", true},
		"a pem block escaped in json": {`{"private_key": "-----BEGIN PRIVATE KEY-----\n` + pemBody + `\n-----END PRIVATE KEY-----\n"}`, true},
		"a crlf pem block in json":    {`"-----BEGIN PRIVATE KEY-----\r\n` + pemBody + `\r\n-----END PRIVATE KEY-----\r\n"`, true},
		"a pem block on one line":     {"-----BEGIN RSA PRIVATE KEY----- " + pemBody + " -----END RSA PRIVATE KEY-----", true},
		"an age key":                  {"AGE-SECRET-KEY-1" + strings.Repeat("QPZRY9X8", 7), true},

		"identity header with no body":  {"a2p2 identity v3\nis the first line", false},
		"a stripe prefix quoted":        {"keys look like sk_live_... in the dashboard", false},
		"an aws prefix quoted":          {"ids start with AKIA... usually", false},
		"a github prefix quoted":        {"ghp_xxx is the shape", false},
		"a prefix in a sentence":        {"use a token that starts with ghp_", false},
		"a lone pem header":             {"the file begins with\n-----BEGIN OPENSSH PRIVATE KEY-----\nand then the body", false},
		"a pem header and a short":      {"-----BEGIN RSA PRIVATE KEY-----\nshort line\n", false},
		"a pem body after its end":      {"-----BEGIN RSA PRIVATE KEY-----\n-----END RSA PRIVATE KEY-----\n" + pemBody, false},
		"an identity version name":      {"a2p2 identity v1 files hold the machine key", false},
		"a putty mention":               {"putty-user-key-file-2 is the format", false},
		"private key words":             {"never commit a private key----- header", false},
		"ordinary engineering chat":     {"I ran make check and the race tests pass; see internal/node/surface_send.go", false},
		"a short anthropic mention":     {"the sk-ant- prefix", false},
		"a public key block":            {"-----BEGIN PUBLIC KEY-----\n" + pemBody + "\n", false},
		"a digest after an empty block": {"-----BEGIN RSA PRIVATE KEY----- -----END RSA PRIVATE KEY----- " + pemBody, false},
		"base64 with no pem header":     {pemBody, false},
		"an age prefix mention only":    {"AGE-SECRET-KEY-1 starts an age key", false},
	} {
		if got := looksSecretText([]byte(tc.text)); got != tc.want {
			t.Errorf("%s: looksSecretText = %v, want %v", name, got, tc.want)
		}
	}
}
