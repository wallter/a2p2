package harness

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
)

// keepLayout returns a text that holds the value of the JSON text updated in
// the layout of orig: whatever did not change keeps its bytes, comments
// included, since harness settings are other people's files. It returns updated
// when it cannot.
func keepLayout(orig, updated []byte) []byte {
	if out, ok := merged(orig, updated); ok {
		return out
	}
	return updated
}

// merged is keepLayout, and says whether it could.
func merged(orig, updated []byte) ([]byte, bool) {
	plain := blank(orig)
	at := len(plain) - len(bytes.TrimLeft(plain, space))
	n := len(bytes.TrimSpace(plain))
	old, val := orig[at:at+n], bytes.TrimSpace(updated)
	if !json.Valid(plain[at:at+n]) || !json.Valid(val) {
		return nil, false
	}
	l := layout{nl: "\n", unit: "  "}
	if bytes.Contains(orig, []byte("\r\n")) {
		l.nl = "\r\n"
	}
	for _, line := range strings.Split(string(plain[at:at+n]), "\n")[1:] {
		if ws := line[:len(line)-len(strings.TrimLeft(line, " \t"))]; ws != "" && strings.TrimSpace(line) != "" {
			l.unit = ws
			break
		}
	}
	out := slices.Concat(orig[:at], l.merge(old, val), orig[at+n:])
	return out, sameJSON(out, val)
}

type layout struct{ nl, unit string }

// part is one member of an object or element of an array: lead and trail are
// the bytes between it and the delimiters around it.
type part struct {
	lead, val, trail []byte
	key              string
	added            bool // was not there before
}

func split(b []byte) (parts []part, tail []byte) {
	plain := blank(b)
	d := json.NewDecoder(bytes.NewReader(plain))
	_, _ = d.Token()
	from := int(d.InputOffset())
	for d.More() {
		var p part
		if b[0] == '{' {
			k, _ := d.Token()
			p.key, _ = k.(string)
		}
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return nil, nil
		}
		end := int(d.InputOffset())
		p.lead, p.val = b[from:end-len(v)], b[end-len(v):end]
		next := len(plain) - len(bytes.TrimLeft(plain[end:], space))
		if plain[next] == ',' {
			p.trail, from = b[end:next], next+1
		} else {
			tail = b[end:next]
		}
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		tail = b[1 : len(b)-1]
	}
	return parts, tail
}

func (l layout) merge(old, val []byte) []byte {
	if sameJSON(old, val) {
		return old
	}
	if old[0] != val[0] || old[0] != '{' && old[0] != '[' {
		return val
	}
	was, tail := split(old)
	now, _ := split(val)
	var out []part
	var gone []byte // the comments of parts that are not in val
	if old[0] == '{' {
		out, gone = l.members(was, now)
	} else {
		out = l.elements(was, now)
	}
	comma, said, after := ending(tail)
	said = l.before(gone, said)
	switch {
	case len(out) == 0:
		comma, after = nil, []byte(l.nl)
		if len(said) == 0 {
			after = nil
		}
	case len(was) == 0:
		after = []byte(l.nl)
	}
	// A new last part comes after what was said before the closing bracket.
	if i := slices.IndexFunc(out, func(p part) bool { return p.added }); i >= 0 {
		out[i].lead, said = l.before(said, out[i].lead), nil
	}
	b := []byte{old[0]}
	for i, p := range out {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(append(append(b, p.lead...), p.val...), p.trail...)
	}
	return slices.Concat(b, comma, l.before(said, slices.Concat(after, old[len(old)-1:])))
}

// before puts what was said before next, with a line break between them where a
// line comment would else take next into it.
func (l layout) before(said, next []byte) []byte {
	lead := next[:len(next)-len(bytes.TrimLeft(next, space))]
	if len(next) > 0 && bytes.Contains(said, []byte("//")) && !bytes.ContainsRune(lead, '\n') {
		return slices.Concat(said, []byte(l.nl), next)
	}
	return slices.Concat(said, next)
}

func (l layout) members(was, now []part) (out []part, gone []byte) {
	want, last := map[string][]byte{}, map[string]int{}
	for _, p := range now {
		want[p.key] = p.val
	}
	for i, p := range was {
		last[p.key] = i
	}
	for i, p := range was {
		v, ok := want[p.key]
		switch {
		case !ok:
			gone = l.before(l.before(gone, notes(p.lead)), bytes.TrimRight(p.trail, space))
			continue
		case last[p.key] != i: // a repeated key: only its last value counts
		default:
			p.val = l.merge(p.val, v)
		}
		p.lead, gone = l.before(gone, p.lead), nil
		out = append(out, p)
	}
	for _, p := range now {
		if _, ok := last[p.key]; !ok {
			key, _ := json.Marshal(p.key)
			out = append(out, l.added(was, append(key, ':'), p.val))
		}
	}
	return out, gone
}

func (l layout) elements(was, now []part) (out []part) {
	has := func(parts []part, v []byte) bool {
		for _, p := range parts {
			if sameJSON(p.val, v) {
				return true
			}
		}
		return false
	}
	i, j := 0, 0
	for i < len(was) || j < len(now) {
		switch {
		case i < len(was) && j < len(now) && sameJSON(was[i].val, now[j].val):
			out = append(out, was[i])
			i, j = i+1, j+1
		case i < len(was) && (j == len(now) || has(was[i+1:], now[j].val)):
			i++
		case i == len(was) || has(now[j+1:], was[i].val):
			out = append(out, l.added(was, nil, now[j].val))
			j++
		default:
			p := was[i]
			p.val = l.merge(p.val, now[j].val)
			out = append(out, p)
			i, j = i+1, j+1
		}
	}
	return out
}

// added lays out a new part like the last one before it.
func (l layout) added(was []part, key, val []byte) part {
	lead := l.nl + l.unit
	if len(was) > 0 {
		s := was[len(was)-1].lead
		plain := blank(s)
		n := len(plain) - len(bytes.TrimLeft(plain, space))
		lead = string(s[:n])
		if len(notes(s)) > 0 { // only the indentation, not the comment
			lead = " "
			if i := bytes.LastIndexByte(s[:n], '\n'); i >= 0 {
				lead = l.nl + string(s[i+1:n-len(bytes.TrimLeft(s[i+1:n], " \t"))])
			}
		}
	}
	var v bytes.Buffer
	if i := strings.LastIndexByte(lead, '\n'); i >= 0 {
		_ = json.Indent(&v, val, lead[i+1:], l.unit)
	} else {
		_ = json.Compact(&v, val)
	}
	if key != nil && strings.Contains(lead, "\n") {
		key = append(key, ' ')
	}
	return part{added: true, lead: []byte(lead), val: append(key, bytes.ReplaceAll(v.Bytes(), []byte("\n"), []byte(l.nl))...)}
}

func sameJSON(a, b []byte) bool {
	parse := func(b []byte) (v any, ok bool) {
		b = blank(b)
		d := json.NewDecoder(bytes.NewReader(b))
		d.UseNumber()
		return v, json.Valid(b) && d.Decode(&v) == nil
	}
	x, ok := parse(a)
	y, ok2 := parse(b)
	return ok && ok2 && reflect.DeepEqual(x, y)
}
