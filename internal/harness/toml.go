package harness

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	tomlPlain = iota
	tomlHeader
	tomlInside
)

func tomlLines(lines []string) []int {
	out := make([]int, len(lines))
	str := ""
	depth := 0
	for i, l := range lines {
		switch {
		case str != "" || depth > 0:
			out[i] = tomlInside
		case strings.HasPrefix(strings.TrimSpace(l), "["):
			out[i] = tomlHeader
			continue
		}
		for j := 0; j < len(l); j++ {
			if str != "" {
				switch {
				case strings.HasPrefix(l[j:], str):

					n := 3
					for n < 5 && j+n < len(l) && l[j+n] == str[0] {
						n++
					}
					j += n - 1
					str = ""
				case str == `"""` && l[j] == '\\':
					j++
				}
				continue
			}
			switch c := l[j]; {
			case strings.HasPrefix(l[j:], `"""`) || strings.HasPrefix(l[j:], `'''`):
				str = l[j : j+3]
				j += 2
			case c == '"':
				for j++; j < len(l) && l[j] != '"'; j++ {
					if l[j] == '\\' {
						j++
					}
				}
			case c == '\'':
				for j++; j < len(l) && l[j] != '\''; j++ {
				}
			case c == '#':
				j = len(l)
			case c == '[' || c == '{':
				depth++
			case (c == ']' || c == '}') && depth > 0:
				depth--
			}
		}
	}
	return out
}

func tomlHeaderName(l string) string {
	parts, ok := tomlHeaderParts(l)
	switch {
	case !ok:
		return tomlUnread
	case parts == nil:
		return "[["
	}
	return "[" + tomlJoin(parts) + "]"
}

const tomlUnread = "[?]"

func tomlHeaderParts(l string) (parts []string, ok bool) {
	t := strings.TrimSpace(l)
	if strings.HasPrefix(t, "[[") {
		return nil, true
	}
	if !strings.HasPrefix(t, "[") {
		return nil, false
	}
	parts, rest, ok := tomlKeyParts(t[1:])
	if !ok || !strings.HasPrefix(rest, "]") {
		return nil, false
	}
	if rest = strings.TrimLeft(rest[1:], " \t\r"); rest != "" && rest[0] != '#' {
		return nil, false
	}
	return parts, true
}

func tomlJoin(parts []string) string {
	q := make([]string, len(parts))
	for i, p := range parts {
		q[i] = p
		if !bareKey(p) {
			q[i] = strconv.Quote(p)
		}
	}
	return strings.Join(q, ".")
}

func bareKey(k string) bool {
	for i := 0; i < len(k); i++ {
		if !bareByte(k[i]) {
			return false
		}
	}
	return k != ""
}

func bareByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

func tomlKeyParts(s string) (parts []string, rest string, ok bool) {
	for {
		s = strings.TrimLeft(s, " \t")
		var p string
		switch {
		case s == "":
			return nil, "", false
		case s[0] == '"':
			if p, s, ok = tomlBasic(s); !ok {
				return nil, "", false
			}
		case s[0] == '\'':
			j := strings.IndexByte(s[1:], '\'')
			if j < 0 {
				return nil, "", false
			}
			p, s = s[1:1+j], s[2+j:]
		default:
			j := 0
			for j < len(s) && bareByte(s[j]) {
				j++
			}
			if j == 0 {
				return nil, "", false
			}
			p, s = s[:j], s[j:]
		}
		parts = append(parts, p)
		s = strings.TrimLeft(s, " \t")
		if !strings.HasPrefix(s, ".") {
			return parts, s, true
		}
		s = s[1:]
	}
}

func tomlBasic(s string) (val, rest string, ok bool) {
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			return b.String(), s[i+1:], true
		}
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		if i++; i >= len(s) {
			return "", "", false
		}
		n := 0
		switch s[i] {
		case 'b':
			b.WriteByte('\b')
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case 'f':
			b.WriteByte('\f')
		case 'r':
			b.WriteByte('\r')
		case 'e':
			b.WriteByte(0x1b)
		case '"', '\\':
			b.WriteByte(s[i])
		case 'x':
			n = 2
		case 'u':
			n = 4
		case 'U':
			n = 8
		default:
			return "", "", false
		}
		if n > 0 {
			if i+n >= len(s) {
				return "", "", false
			}
			r, err := strconv.ParseUint(s[i+1:i+1+n], 16, 32)
			if err != nil || !utf8.ValidRune(rune(r)) {
				return "", "", false
			}
			b.WriteRune(rune(r))
			i += n
		}
	}
	return "", "", false
}

func tomlKey(l string) (key []string, value string, ok bool) {
	key, rest, ok := tomlKeyParts(l)
	if !ok || !strings.HasPrefix(rest, "=") {
		return nil, "", false
	}
	return key, rest[1:], true
}

func tomlValue(v string) (val string, ok bool) {
	v = strings.TrimSpace(v)
	switch {
	case strings.HasPrefix(v, `"""`) || strings.HasPrefix(v, `'''`):
		q := v[:3]
		body, after, closed := strings.Cut(v[3:], q)
		if !closed || strings.ContainsAny(body, `"'\`) || strings.HasPrefix(after, q[:1]) {
			return "", false
		}
		return body, true
	case strings.HasPrefix(v, `"`):
		if s, _, ok := tomlBasic(v); ok {
			return s, true
		}
	case strings.HasPrefix(v, `'`):
		if j := strings.IndexByte(v[1:], '\''); j >= 0 {
			return v[1 : 1+j], true
		}
	}
	v, _, _ = strings.Cut(v, "#")
	return strings.TrimSpace(v), true
}
