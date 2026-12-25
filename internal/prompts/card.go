package prompts

import (
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// Card is an open prompt as a person sees it. ID is random and of the Board; an
// answer names it together with Hash, which covers all that is shown.
type Card struct {
	Prompt
	Hash string `json:"hash"`
}

func hash(p Prompt) string {
	j, _ := json.Marshal([]any{p.Harness, p.Session, p.Name, p.Folder, p.Tool, p.Text, p.Whole})
	sum := sha512.Sum384(j)
	return hex.EncodeToString(sum[:])
}

// cut leaves the beginning of a text that is too long, at the end of a character.
func cut(s string) string {
	if len(s) <= MaxText {
		return s
	}
	n := MaxText
	for n > 0 && s[n]&0xc0 == 0x80 {
		n--
	}
	return s[:n]
}

// ValidID reports whether an ID that another computer gave is one of a Board: only
// such an ID is put on a screen as it is.
func ValidID(id string) bool {
	return len(id) >= 20 && len(id) <= 64 && strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") == ""
}
