package core

import (
	"errors"
	"unicode/utf8"
)

var (
	errJSONUTF8   = errors.New("invalid utf-8 or lone surrogate")
	errJSONSyntax = errors.New("not strict json")
)

func validText(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	in := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if !in {
			in = c == '"'
			continue
		}
		switch c {
		case '"':
			in = false
		case '\\':
			if i+1 < len(b) && b[i+1] == 'u' {
				r, ok := hex4(b, i+2)
				if !ok {
					i++
					continue
				}
				switch {
				case r >= 0xDC00 && r <= 0xDFFF:
					return false
				case r >= 0xD800 && r <= 0xDBFF:
					if i+11 >= len(b) || b[i+6] != '\\' || b[i+7] != 'u' {
						return false
					}
					lo, ok := hex4(b, i+8)
					if !ok || lo < 0xDC00 || lo > 0xDFFF {
						return false
					}
					i += 11
				default:
					i += 5
				}
				continue
			}
			i++
		}
	}
	return true
}

func hex4(b []byte, i int) (rune, bool) {
	if i+4 > len(b) {
		return 0, false
	}
	var r rune
	for _, c := range b[i : i+4] {
		switch {
		case c >= '0' && c <= '9':
			r = r<<4 | rune(c-'0')
		case c >= 'a' && c <= 'f':
			r = r<<4 | rune(c-'a'+10)
		case c >= 'A' && c <= 'F':
			r = r<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	return r, true
}
