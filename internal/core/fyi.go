package core

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const fyiWord = "FYI"

// IsFYI reports whether a text only informs: its first word is FYI, in any
// case. Names it starts with, such as @everyone or @bob, are addresses and not
// words. Such a message is unread mail that wakes nobody and gets no hook line
// of its own; it comes with the next read.
func IsFYI(text string) bool {
	for word := range strings.FieldsSeq(text) {
		if len(word) > 1 && word[0] == '@' {
			continue
		}
		n := len(fyiWord)
		if len(word) < n || !strings.EqualFold(word[:n], fyiWord) {
			return false
		}
		next, _ := utf8.DecodeRuneInString(word[n:])
		return len(word) == n || unicode.IsPunct(next)
	}
	return false
}
