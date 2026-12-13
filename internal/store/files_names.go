package store

// The names a2p2 gives files: manifest names made safe as one path
// element.

import (
	"fmt"
	"path"
	"strings"
)

// windowsReserved are names Windows will not create, with any extension.
var windowsReserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM0": true, "LPT0": true, "CONIN$": true, "CONOUT$": true, "CLOCK$": true,
	"COM¹": true, "COM²": true, "COM³": true, "LPT¹": true, "LPT²": true, "LPT³": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true}

// maxSafeName is the most bytes of a name SafeName makes (PROTOCOL 10.8).
const maxSafeName = 200

// SafeName is a manifest name made safe as one path element (PROTOCOL
// 10.8): every character other than a letter, a digit, a space or ._-+()
// becomes _ ; no leading or trailing dots or spaces; a Windows reserved
// name is prefixed with _ ; at most 200 bytes; never empty, "." or "..".
// Unicode is not normalised (that would need a dependency): a combining
// mark is not a letter, so it becomes _.
func SafeName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == ' ' || r == '.' || r == '_' || r == '-' || r == '+' || r == '(' || r == ')',
			r >= '0' && r <= '9', isLetter(r):
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	cut := func(s string) string {
		for len(s) > maxSafeName {
			_, size := lastRune(s)
			s = strings.TrimRight(s[:len(s)-size], ". ")
		}
		return s
	}
	out := cut(strings.Trim(b.String(), ". "))
	if out == "" {
		out = "file"
	}
	stem := strings.ToUpper(strings.SplitN(out, ".", 2)[0])
	if windowsReserved[strings.TrimRight(stem, " ")] {
		out = cut("_" + out)
	}
	return out
}

func numbered(name string, i int) string {
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if stem == "" {
		stem, ext = name, ""
	}
	return fmt.Sprintf("%s (%d)%s", stem, i, ext)
}
