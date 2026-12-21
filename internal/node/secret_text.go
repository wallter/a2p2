package node

import (
	"bytes"
	"slices"
)

const (
	pemBodyMinBase64 = 40
	identityHexMin   = 64
)

var (
	pemBegin           = []byte("-----begin ")
	identityHeaderText = []byte("a2p2 identity v")
	pemEnd             = []byte("-----end ")
	escapedNewline     = []byte(`\n`)
	escapedReturn      = []byte(`\r`)
	pemKeyEndings      = [][]byte{[]byte("private key-----"), []byte("private key block-----")}
)

const secretTextMessage = "the text looks like it holds a secret (a key or token); do not paste secrets into messages. " +
	"If this is a false positive, send again with --allow-secret (MCP: the send tool with allow_secret, and reply_to for a reply; reply and ask_human have none)"

func checkSecretText(text string, choices []string, allow bool) error {
	if allow {
		return nil
	}
	if !looksSecretText([]byte(text)) && !slices.ContainsFunc(choices, func(c string) bool { return looksSecretText([]byte(c)) }) {
		return nil
	}
	return codedErr(ErrorSecretInPlaintext, "%s", secretTextMessage)
}

func looksSecretText(text []byte) bool {
	return hasSecretToken(text) || hasPEMBody(text)
}

func isBase64Char(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '+' || b == '/' || b == '='
}

func isBase64Line(line []byte) bool {
	line = bytes.TrimSpace(line)
	if len(line) < pemBodyMinBase64 {
		return false
	}
	for _, b := range line {
		if !isBase64Char(b) {
			return false
		}
	}
	return true
}

func isHexLine(line []byte) bool {
	line = bytes.TrimSpace(line)
	if len(line) < identityHexMin {
		return false
	}
	for _, b := range line {
		if !(b >= '0' && b <= '9' || b >= 'a' && b <= 'f' || b >= 'A' && b <= 'F') {
			return false
		}
	}
	return true
}

func hasPEMBody(text []byte) bool {
	var body func([]byte) bool
	text = bytes.ReplaceAll(bytes.ToLower(text), escapedReturn, nil)
	text = bytes.ReplaceAll(text, escapedNewline, []byte("\n"))
	for _, line := range bytes.Split(text, []byte("\n")) {
		switch {
		case bytes.Contains(line, pemBegin):
			body = nil
			for _, end := range pemKeyEndings {
				if i := bytes.Index(line, end); i >= 0 {
					body = isBase64Line
					tail := line[i+len(end):]
					if j := bytes.Index(tail, pemEnd); j >= 0 {
						tail, body = tail[:j], nil
					}
					if slices.ContainsFunc(bytes.Fields(tail), isBase64Line) {
						return true
					}
				}
			}
		case bytes.Contains(line, identityHeaderText):
			body = isHexLine
		case bytes.Contains(line, pemEnd):
			body = nil
		case body != nil && body(line):
			return true
		}
	}
	return false
}
