// The JSON with comments of OpenCode's and Pi's settings files.

package harness

import (
	"bytes"
	"slices"
)

// scanJSONC returns b with its comments, and each comma before a closing
// bracket, as spaces: plain JSON of the same length with the same lines. It
// also returns the comments, without the space at their end. A comment that never ends leaves b as it is,
// which is not JSON.
func scanJSONC(b []byte) (plain []byte, comments []string) {
	plain = slices.Clone(b)
	comma, last := -1, byte(0)
	for i := 0; i < len(b); i++ {
		switch c := b[i]; {
		case c == '"':
			for i++; i < len(b) && b[i] != '"'; i++ {
				if b[i] == '\\' {
					i++
				}
			}
			comma, last = -1, c
		case c == '/' && i+1 < len(b) && (b[i+1] == '/' || b[i+1] == '*'):
			end := len(b)
			if b[i+1] == '/' {
				if n := bytes.IndexByte(b[i:], '\n'); n >= 0 {
					end = i + n
				}
			} else if n := bytes.Index(b[i+2:], []byte("*/")); n >= 0 {
				end = i + n + 4
			} else {
				return b, nil
			}
			comments = append(comments, string(bytes.TrimRight(b[i:end], space)))
			for ; i < end; i++ {
				if plain[i] != '\n' && plain[i] != '\r' {
					plain[i] = ' '
				}
			}
			i--
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
		default:
			switch {
			case c == ',' && last != '{' && last != '[' && last != ',':
				comma = i
			case (c == '}' || c == ']') && comma >= 0:
				plain[comma] = ' '
				comma = -1
			default:
				comma = -1
			}
			last = c
		}
	}
	return plain, comments
}

func blank(b []byte) []byte {
	plain, _ := scanJSONC(b)
	return plain
}

func sameComments(a, b []byte) bool {
	_, x := scanJSONC(a)
	_, y := scanJSONC(b)
	return slices.Equal(x, y)
}

// holdsComments reports whether the object at path in b has a comment in it, or
// between its key and it.
func holdsComments(b []byte, path []string) bool {
	plain := blank(b)
	v := b[len(plain)-len(bytes.TrimLeft(plain, space)):]
	var lead []byte
	for _, key := range path {
		if len(v) == 0 || v[0] != '{' {
			return false
		}
		parts, _ := split(v)
		v = nil
		for _, p := range parts {
			if p.key == key {
				lead, v = p.lead, p.val
			}
		}
	}
	_, inside := scanJSONC(v)
	_, before := scanJSONC(lead)
	_, beforeKey := scanJSONC(notes(lead))
	return len(inside) > 0 || len(before) > len(beforeKey)
}

const space = " \t\r\n"

// notes is the part of the space before a key or a value that holds comments.
func notes(lead []byte) []byte {
	plain := blank(lead)
	n := len(plain) - len(bytes.TrimLeft(plain, space))
	return bytes.TrimRight(lead[:n], space)
}

// ending takes apart the bytes before a closing bracket: a trailing comma, the
// comments, and the space after them.
func ending(tail []byte) (comma, said, after []byte) {
	if i := bytes.IndexByte(blank(tail), ','); i >= 0 {
		comma, tail = []byte(","), slices.Concat(tail[:i], tail[i+1:])
	}
	n := len(bytes.TrimRight(tail, space))
	return comma, tail[:n], tail[n:]
}
