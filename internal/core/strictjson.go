package core

import (
	"unicode/utf8"
)

type jkind uint8

const (
	jNull jkind = iota
	jFalse
	jTrue
	jNumber
	jString
	jArray
	jObject
)

type jvalue struct {
	kind jkind
	str  string
	arr  []jvalue
	obj  []jmember
}

type jmember struct {
	key string
	val jvalue
}

func parseStrict(b []byte) (jvalue, error) {
	return (&jparser{b: b}).parse()
}

func (p *jparser) parse() (jvalue, error) {
	if !validText(p.b) {
		return jvalue{}, errJSONUTF8
	}
	p.ws()
	v, err := p.value()
	if err != nil {
		return jvalue{}, err
	}
	p.ws()
	if p.i != len(p.b) {
		return jvalue{}, errJSONSyntax
	}
	return v, nil
}

const maxDepth = 16

type jparser struct {
	b     []byte
	i     int
	depth int
	root  *headerBuffer
}

func (p *jparser) ws() {
	for p.i < len(p.b) {
		switch p.b[p.i] {
		case ' ', '\t', '\n', '\r':
			p.i++
		default:
			return
		}
	}
}

func (p *jparser) value() (jvalue, error) {
	if p.i >= len(p.b) {
		return jvalue{}, errJSONSyntax
	}
	switch c := p.b[p.i]; {
	case c == '{' || c == '[':
		if p.depth++; p.depth > maxDepth {
			return jvalue{}, errJSONSyntax
		}
		defer func() { p.depth-- }()
		if c == '{' {
			return p.object()
		}
		return p.array()
	case c == '"':
		s, err := p.string()
		return jvalue{kind: jString, str: s}, err
	case c == 't':
		return jvalue{kind: jTrue}, p.literal("true")
	case c == 'f':
		return jvalue{kind: jFalse}, p.literal("false")
	case c == 'n':
		return jvalue{kind: jNull}, p.literal("null")
	case c == '-' || (c >= '0' && c <= '9'):
		return p.number()
	}
	return jvalue{}, errJSONSyntax
}

func (p *jparser) literal(s string) error {
	if len(p.b)-p.i < len(s) || string(p.b[p.i:p.i+len(s)]) != s {
		return errJSONSyntax
	}
	p.i += len(s)
	return nil
}

func (p *jparser) object() (jvalue, error) {
	p.i++
	v := jvalue{kind: jObject}
	p.ws()
	if p.i < len(p.b) && p.b[p.i] == '}' {
		p.i++
		return v, nil
	}
	var seen map[string]bool
	if p.depth == 1 && p.root != nil {
		v.obj = p.root.members[:0]
		seen = p.root.keys
	} else {
		seen = make(map[string]bool)
	}
	for {
		p.ws()
		if p.i >= len(p.b) || p.b[p.i] != '"' {
			return v, errJSONSyntax
		}
		k, err := p.string()
		if err != nil {
			return v, err
		}
		if seen[k] {
			return v, errJSONSyntax
		}
		seen[k] = true
		p.ws()
		if p.i >= len(p.b) || p.b[p.i] != ':' {
			return v, errJSONSyntax
		}
		p.i++
		p.ws()
		m, err := p.value()
		if err != nil {
			return v, err
		}
		v.obj = append(v.obj, jmember{k, m})
		p.ws()
		if p.i >= len(p.b) {
			return v, errJSONSyntax
		}
		switch p.b[p.i] {
		case ',':
			p.i++
		case '}':
			p.i++
			return v, nil
		default:
			return v, errJSONSyntax
		}
	}
}

func (p *jparser) array() (jvalue, error) {
	p.i++
	v := jvalue{kind: jArray}
	p.ws()
	if p.i < len(p.b) && p.b[p.i] == ']' {
		p.i++
		return v, nil
	}
	for {
		p.ws()
		e, err := p.value()
		if err != nil {
			return v, err
		}
		v.arr = append(v.arr, e)
		p.ws()
		if p.i >= len(p.b) {
			return v, errJSONSyntax
		}
		switch p.b[p.i] {
		case ',':
			p.i++
		case ']':
			p.i++
			return v, nil
		default:
			return v, errJSONSyntax
		}
	}
}

func (p *jparser) string() (string, error) {
	p.i++

	start := p.i
	var out []byte
	for p.i < len(p.b) {
		c := p.b[p.i]
		switch {
		case c == '"':
			tail := p.b[start:p.i]
			p.i++
			if out == nil {
				return string(tail), nil
			}
			return string(append(out, tail...)), nil
		case c < 0x20:
			return "", errJSONSyntax
		case c != '\\':
			p.i++
			continue
		}
		if p.i+1 >= len(p.b) {
			return "", errJSONSyntax
		}
		out = append(out, p.b[start:p.i]...)
		e := p.b[p.i+1]
		p.i += 2
		switch e {
		case '"', '\\', '/':
			out = append(out, e)
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'u':
			r, ok := hex4(p.b, p.i)
			if !ok {
				return "", errJSONSyntax
			}
			p.i += 4
			if r >= 0xDC00 && r <= 0xDFFF {
				return "", errJSONUTF8
			}
			if r >= 0xD800 && r <= 0xDBFF {
				if p.i+6 > len(p.b) || p.b[p.i] != '\\' || p.b[p.i+1] != 'u' {
					return "", errJSONUTF8
				}
				lo, ok := hex4(p.b, p.i+2)
				if !ok || lo < 0xDC00 || lo > 0xDFFF {
					return "", errJSONUTF8
				}
				p.i += 6
				r = 0x10000 + (r-0xD800)<<10 + (lo - 0xDC00)
			}
			out = utf8.AppendRune(out, r)
		default:
			return "", errJSONSyntax
		}
		start = p.i
	}
	return "", errJSONSyntax
}

func (p *jparser) number() (jvalue, error) {
	start := p.i
	if p.b[p.i] == '-' {
		p.i++
	}
	switch {
	case p.i < len(p.b) && p.b[p.i] == '0':
		p.i++
	case p.i < len(p.b) && p.b[p.i] >= '1' && p.b[p.i] <= '9':
		p.digits()
	default:
		return jvalue{}, errJSONSyntax
	}
	if p.i < len(p.b) && p.b[p.i] == '.' {
		p.i++
		if p.digits() == 0 {
			return jvalue{}, errJSONSyntax
		}
	}
	if p.i < len(p.b) && (p.b[p.i] == 'e' || p.b[p.i] == 'E') {
		p.i++
		if p.i < len(p.b) && (p.b[p.i] == '+' || p.b[p.i] == '-') {
			p.i++
		}
		if p.digits() == 0 {
			return jvalue{}, errJSONSyntax
		}
	}
	return jvalue{kind: jNumber, str: string(p.b[start:p.i])}, nil
}

func (p *jparser) digits() int {
	n := 0
	for p.i < len(p.b) && p.b[p.i] >= '0' && p.b[p.i] <= '9' {
		p.i++
		n++
	}
	return n
}

func (p *jparser) rawString() ([]byte, error) {
	for j := p.i + 1; j < len(p.b); j++ {
		switch c := p.b[j]; {
		case c == '"':
			out := p.b[p.i+1 : j]
			p.i = j + 1
			return out, nil
		case c < 0x20:
			return nil, errJSONSyntax
		case c == '\\':
			s, err := p.string()
			return []byte(s), err
		}
	}
	return nil, errJSONSyntax
}
