package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

type yamlDoc struct {
	lines   []string
	eol     string
	finalNL bool
	head    int
	headVal bool
	end     int
	indent  string
	entry   int
	eod     int
}

func indentOf(l string) string { return l[:len(l)-len(strings.TrimLeft(l, " \t"))] }

func significant(l string) bool {
	t := strings.TrimSpace(l)
	return t != "" && !strings.HasPrefix(t, "#")
}

func keyIs(t, k string) (rest string, ok bool) {
	for _, q := range []string{k, `"` + k + `"`, `'` + k + `'`} {
		if r, ok := strings.CutPrefix(t, q+":"); ok && (r == "" || r[0] == ' ' || r[0] == '\t') {
			r = strings.TrimSpace(r)
			if strings.HasPrefix(r, "#") {
				r = ""
			} else if i := strings.Index(r, " #"); i >= 0 {
				r = strings.TrimSpace(r[:i])
			}
			return r, true
		}
	}
	return "", false
}

func isKeyLine(t string) bool {
	if t == "" || strings.ContainsRune("-[{>|!&*?%@`", rune(t[0])) {
		return false
	}
	if t[0] == '"' || t[0] == '\'' {
		j := strings.IndexByte(t[1:], t[0])
		return j >= 0 && strings.HasPrefix(t[j+2:], ":")
	}
	i := strings.Index(t, ":")
	return i > 0 && (i == len(t)-1 || t[i+1] == ' ' || t[i+1] == '\t')
}

var errYAML = errors.New("yaml")

func refuseYAML(why string) error {
	return fmt.Errorf("%w: config.yaml %s; a2p2 will not edit it. Add an a2p2 entry under mcp_servers yourself", errYAML, why)
}

func parseHermes(b []byte) (*yamlDoc, error) {
	s := string(b)
	y := &yamlDoc{eol: "\n", head: -1, entry: -1, eod: -1}
	crlf, lf := strings.Count(s, "\r\n"), strings.Count(s, "\n")
	switch {
	case crlf > 0 && crlf == lf:
		y.eol = "\r\n"
	case crlf > 0:
		return nil, refuseYAML("mixes line endings")
	}
	if s != "" {
		y.finalNL = strings.HasSuffix(s, y.eol)
		y.lines = strings.Split(strings.TrimSuffix(s, y.eol), y.eol)
	}
	if strings.ContainsRune(strings.Join(y.lines, ""), '\r') {
		return nil, refuseYAML("has a carriage return inside a line")
	}
	first := true
	for i, l := range y.lines {
		if !significant(l) {
			continue
		}
		ind := indentOf(l)
		if strings.Contains(ind, "\t") {
			return nil, refuseYAML("is indented with tabs")
		}
		if ind != "" {
			if first {
				return nil, refuseYAML("does not start at the left margin")
			}
			continue
		}
		t := strings.TrimSpace(l)
		if t == "---" && first {
			continue
		}
		first = false
		if t == "---" || strings.HasPrefix(t, "--- ") || t == "..." {
			return nil, refuseYAML("holds more than one document")
		}
		if !isKeyLine(t) {
			return nil, refuseYAML("is not a block mapping")
		}
		rest, ok := keyIs(t, "mcp_servers")
		if !ok {
			continue
		}
		if y.head >= 0 {
			return nil, refuseYAML("has mcp_servers twice")
		}
		switch rest {
		case "":
		case "{}", "null", "~":
			y.headVal = true
		default:
			return nil, refuseYAML("has mcp_servers in flow style or as a scalar")
		}
		y.head = i
	}
	if y.head < 0 {
		return y, nil
	}
	y.end = len(y.lines)
	for i := y.head + 1; i < len(y.lines); i++ {
		if significant(y.lines[i]) && indentOf(y.lines[i]) == "" {
			y.end = i
			break
		}
	}
	for i := y.head + 1; i < y.end; i++ {
		l := y.lines[i]
		if !significant(l) {
			continue
		}
		if y.headVal {
			return nil, refuseYAML("has a value for mcp_servers and entries under it")
		}
		if y.indent == "" {
			y.indent = indentOf(l)
		}
		ind := indentOf(l)
		if len(ind) < len(y.indent) {
			return nil, refuseYAML("has an mcp_servers block a2p2 cannot follow")
		}
		if ind != y.indent {
			continue
		}
		t := strings.TrimSpace(l)
		if !isKeyLine(t) {
			return nil, refuseYAML("has mcp_servers that is not a mapping")
		}
		if y.entry >= 0 && y.eod < 0 {
			y.eod = i
		}
		if _, ok := keyIs(t, "a2p2"); ok {
			if y.entry >= 0 {
				return nil, refuseYAML("has two a2p2 entries")
			}
			y.entry, y.eod = i, -1
		}
	}
	if y.entry >= 0 && y.eod < 0 {
		y.eod = y.end
	}
	if y.entry >= 0 {

		for y.eod > y.entry+1 && !significant(y.lines[y.eod-1]) {
			y.eod--
		}
	}
	return y, nil
}

func (y *yamlDoc) text(lines []string, finalNL bool) []byte {
	if len(lines) == 0 {
		return nil
	}
	s := strings.Join(lines, y.eol)
	if finalNL {
		s += y.eol
	}
	return []byte(s)
}

func yamlString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func (y *yamlDoc) withEntry(entry []string) (lines []string, finalNL bool) {
	finalNL = y.finalNL
	switch {
	case y.head < 0:
		lines = append(slices.Clone(y.lines), "mcp_servers:")
		return append(lines, entry...), true
	case y.entry >= 0:
		lines = slices.Concat(y.lines[:y.entry], entry, y.lines[y.eod:])
	default:
		h := y.lines[y.head]
		if y.headVal {
			h = "mcp_servers:"
			if i := strings.Index(y.lines[y.head], " #"); i >= 0 {
				h += y.lines[y.head][i:]
			}
		}
		lines = slices.Concat(y.lines[:y.head], []string{h}, entry, y.lines[y.head+1:])
	}
	if y.head == len(y.lines)-1 || (y.entry >= 0 && y.eod == len(y.lines)) {
		finalNL = true
	}
	return lines, finalNL
}

func checkHermes(b []byte, want []string, keep []string) error {
	y, err := parseHermes(b)
	if err != nil {
		return fmt.Errorf("a2p2 computed a config.yaml it cannot read back (%v); nothing was written", err)
	}
	switch {
	case want == nil && y.entry >= 0:
		return errors.New("a2p2's entry is still in the computed config.yaml; nothing was written")
	case want != nil && (y.entry < 0 || !slices.Equal(y.lines[y.entry:y.eod], want)):
		return errors.New("the computed config.yaml does not hold the intended a2p2 entry; nothing was written")
	}
	rest := y.lines
	if y.entry >= 0 {
		rest = slices.Concat(y.lines[:y.entry], y.lines[y.eod:])
	}
	i := 0
	for _, l := range rest {
		if i < len(keep) && l == keep[i] {
			i++
		}
	}
	if i != len(keep) {
		return errors.New("the computed config.yaml lost a line of the original; nothing was written")
	}
	return nil
}

func (y *yamlDoc) outside() []string {
	var out []string
	for i, l := range y.lines {
		if (y.entry >= 0 && i >= y.entry && i < y.eod) || (y.headVal && i == y.head) {
			continue
		}
		out = append(out, l)
	}
	return out
}
