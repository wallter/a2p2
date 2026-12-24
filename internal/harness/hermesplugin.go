// plugins.enabled in Hermes's config.yaml: Hermes loads a plugin only if it is
// listed there. hermes plugins enable would rewrite the whole file, so a2p2
// edits the usual forms itself and leaves any other to the person.

package harness

import (
	"slices"
	"strings"
)

const hermesEnableByHand = "a2p2 cannot read or edit plugins.enabled in config.yaml: run hermes plugins enable a2p2 once, or mail wakes no session"

// enabledList is the list plugins.enabled in the lines of a config.yaml.
type enabledList struct {
	top, end int // the lines of the block plugins; top is -1 if there is none
	at, last int // the line enabled, or -1, and the last line of its list
	indent   string
	names    []string
	ok       bool // a2p2 can edit it
}

func findEnabled(lines []string) enabledList {
	e := enabledList{top: -1, at: -1, indent: "  ", ok: true}
	for i, l := range lines {
		if _, is := keyIs(strings.TrimSpace(l), "plugins"); is && indentOf(l) == "" {
			e.top = i
			break
		}
	}
	if e.top < 0 {
		return e
	}
	e.end = e.top + 1
	for e.end < len(lines) && (!significant(lines[e.end]) || indentOf(lines[e.end]) != "") {
		e.end++
	}
	if strings.TrimSpace(lines[e.top]) != "plugins:" {
		e.ok = false
		return e
	}
	first := true
	for i := e.top + 1; i < e.end; i++ {
		l, t := lines[i], strings.TrimSpace(lines[i])
		if !significant(l) {
			continue
		}
		if first {
			e.indent, first = indentOf(l), false
		}
		if e.at >= 0 {
			item, is := strings.CutPrefix(t, "- ")
			if !is {
				if len(indentOf(l)) > len(e.indent) {
					e.ok = false
				}
				break
			}
			e.names, e.last = append(e.names, plainName(item)), i
			continue
		}
		rest, is := keyIs(t, "enabled")
		if !is || indentOf(l) != e.indent {
			continue
		}
		e.at, e.last = i, i
		if rest == "" {
			continue
		}
		list, open := strings.CutPrefix(rest, "[")
		list, shut := strings.CutSuffix(list, "]")
		e.ok = open && shut && !strings.Contains(t, "#") && !strings.ContainsAny(list, "[]{}")
		names := strings.Split(list, ",")
		for i, name := range names {
			switch name = strings.TrimSpace(name); {
			case name != "":
				e.names = append(e.names, plainName(name))
			case i < len(names)-1: // only the last comma may have nothing after it
				e.ok = false
			}
		}
		break
	}
	return e
}

func plainName(s string) string {
	s, _, _ = strings.Cut(s, " #")
	return strings.Trim(strings.TrimSpace(s), `"'`)
}

// hermesEnable lists a2p2 under plugins.enabled, if it can.
func hermesEnable(b []byte) ([]byte, error) {
	y, err := parseHermes(b)
	if err != nil {
		return nil, err
	}
	e := findEnabled(y.lines)
	if !e.ok || slices.Contains(e.names, "a2p2") {
		return b, nil
	}
	lines := slices.Clone(y.lines)
	switch {
	case e.top < 0:
		lines = append(lines, "plugins:", "  enabled: [a2p2]")
	case e.at < 0:
		lines = slices.Insert(lines, e.top+1, e.indent+"enabled: [a2p2]")
	case e.last > e.at:
		lines = slices.Insert(lines, e.last+1, indentOf(lines[e.last])+"- a2p2")
	case len(e.names) == 0:
		lines[e.at] = e.indent + "enabled: [a2p2]"
	default:
		list := strings.TrimRight(strings.TrimSuffix(strings.TrimRight(lines[e.at], " "), "]"), " ")
		lines[e.at] = strings.TrimSuffix(list, ",") + ", a2p2]"
	}
	return y.text(lines, true), nil
}

// hermesDisable takes a2p2 off the list, and drops a list that held nothing else.
func hermesDisable(b []byte) ([]byte, error) {
	y, err := parseHermes(b)
	if err != nil {
		return nil, err
	}
	e := findEnabled(y.lines)
	if !e.ok || !slices.Contains(e.names, "a2p2") {
		return b, nil
	}
	lines := slices.Clone(y.lines)
	if e.last > e.at {
		for i := e.last; i > e.at; i-- {
			if item, is := strings.CutPrefix(strings.TrimSpace(lines[i]), "- "); is && plainName(item) == "a2p2" {
				lines = slices.Delete(lines, i, i+1)
			}
		}
		if len(e.names) == 1 {
			lines[e.at] = e.indent + "enabled: []"
		}
	} else {
		before, list, _ := strings.Cut(strings.TrimRight(lines[e.at], " "), "[")
		rest := slices.DeleteFunc(strings.Split(strings.TrimSuffix(list, "]"), ","), func(n string) bool { return plainName(n) == "a2p2" })
		lines[e.at] = before + "[" + strings.Join(rest, ",") + "]"
	}
	if len(e.names) == 1 {
		lines = dropEmptyEnabled(lines)
	}
	return y.text(lines, true), nil
}

// dropEmptyEnabled removes an empty plugins.enabled, and plugins if that was
// all it held: they mean nothing to Hermes.
func dropEmptyEnabled(lines []string) []string {
	e := findEnabled(lines)
	if !e.ok || e.at < 0 || len(e.names) > 0 {
		return lines
	}
	lines = slices.Delete(slices.Clone(lines), e.at, e.at+1)
	for _, l := range lines[e.top+1 : e.end-1] {
		if strings.TrimSpace(l) != "" {
			return lines
		}
	}
	return slices.Delete(lines, e.top, e.top+1)
}

// hermesTodo says what the person must do before the plugin runs, or "".
func hermesTodo(o Options) string {
	path, err := hermesPath(o)
	if err != nil {
		return ""
	}
	b, _, _ := readMaybe(path)
	if y, err := parseHermes(b); err == nil && slices.Contains(findEnabled(y.lines).names, "a2p2") {
		return ""
	}
	return hermesEnableByHand
}
