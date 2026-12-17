package core

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const EveryoneMark = "@everyone"

func MarkedForEveryone(text string) bool {
	n := len(EveryoneMark)
	if len(text) < n || !strings.EqualFold(text[:n], EveryoneMark) {
		return false
	}
	if len(text) == n {
		return true
	}
	r, _ := utf8.DecodeRuneInString(text[n:])
	return unicode.IsSpace(r) || unicode.IsPunct(r)
}
