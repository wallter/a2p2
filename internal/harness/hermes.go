package harness

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
)

var hermesAdapter = fileAdapter{
	cli:  "hermes",
	path: hermesPath,
	what: "MCP server",
	add: func(b []byte, o Options) ([]byte, error) {
		b, err := hermesAdd(b, o)
		if err != nil {
			return nil, err
		}
		return hermesEnable(b)
	},
	del: func(b []byte) ([]byte, bool, error) {
		on, had, err := hermesDel(b)
		if err != nil {
			return nil, false, err
		}
		off, err := hermesDisable(on)
		return off, had || !bytes.Equal(on, off), err
	},
	prior:  hermesPrior,
	put:    hermesPut,
	empty:  func(b []byte) bool { return len(bytes.TrimSpace(b)) == 0 },
	same:   hermesSame,
	find:   hermesFind,
	todo:   hermesTodo,
	plugin: []pluginFile{{"hermes/plugin.yaml", "plugins/a2p2/plugin.yaml"}, {"hermes/__init__.py", "plugins/a2p2/__init__.py"}},
	notes:  []string{restartNote, "its tools appear as mcp_a2p2_<tool>, and it needs a model context of at least 64K tokens"},
}

func hermesDir(o Options) (string, error) {
	return envOr(o, "HERMES_HOME", ".hermes")
}

func hermesPath(o Options) (string, error) {
	dir, err := hermesDir(o)
	return filepath.Join(dir, "config.yaml"), err
}

func hermesEntry(indent string, o Options) []string {
	args := []string{}
	for _, a := range []string{"mcp", "--harness", "hermes"} {
		args = append(args, yamlString(a))
	}
	e := []string{
		indent + "a2p2:",
		indent + indent + "command: " + yamlString(o.Binary),
		indent + indent + "args: [" + strings.Join(args, ", ") + "]",
	}
	if h := otherHome(o); h != "" {
		e = append(e, indent+indent+"env:", indent+indent+indent+"A2P2_HOME: "+yamlString(h))
	}
	return e
}

func hermesAdd(b []byte, o Options) ([]byte, error) {
	y, err := parseHermes(b)
	if err != nil {
		return nil, err
	}
	ind := y.indent
	if ind == "" {
		ind = "  "
	}
	e := hermesEntry(ind, o)
	if y.entry >= 0 && slices.Equal(y.lines[y.entry:y.eod], e) {
		return b, nil
	}
	out := y.text(y.withEntry(e))
	return out, checkHermes(out, e, y.outside())
}

func hermesDel(b []byte) ([]byte, bool, error) {
	y, err := parseHermes(b)
	if err != nil {
		return nil, false, err
	}
	if y.entry < 0 {
		return b, false, nil
	}
	lines := slices.Concat(y.lines[:y.entry], y.lines[y.eod:])
	keep := y.outside()

	left := false
	for _, l := range lines[y.head+1 : y.end-(y.eod-y.entry)] {
		left = left || strings.TrimSpace(l) != ""
	}
	if !left && strings.TrimSpace(lines[y.head]) == "mcp_servers:" {
		lines = slices.Delete(lines, y.head, y.head+1)
		keep = slices.Delete(slices.Clone(keep), y.head, y.head+1)
	}

	out := y.text(lines, y.finalNL || y.eod == len(y.lines))
	return out, true, checkHermes(out, nil, keep)
}

func hermesPrior(b []byte) (bool, string, error) {
	y, err := parseHermes(b)
	if err != nil || y.entry < 0 {
		return false, "", err
	}
	return true, strings.Join(y.lines[y.entry:y.eod], "\n"), nil
}

func hermesPut(b []byte, prior string) ([]byte, error) {
	y, err := parseHermes(b)
	if err != nil {
		return nil, err
	}
	if y.entry >= 0 {
		return nil, refuseYAML("already has an a2p2 entry again")
	}
	e := strings.Split(prior, "\n")
	out := y.text(y.withEntry(e))
	return out, checkHermes(out, e, y.outside())
}

func hermesSame(a, b []byte) bool {
	norm := func(x []byte) string {
		y, err := parseHermes(x)
		if err != nil {
			return string(x)
		}
		lines := y.lines
		if y.head >= 0 && y.indent == "" {
			lines = slices.Delete(slices.Clone(lines), y.head, y.head+1)
		}
		return strings.Join(dropEmptyEnabled(lines), "\n")
	}
	return norm(a) == norm(b)
}

func hermesFind(o Options) (bool, string, error) {
	path, err := hermesPath(o)
	if err != nil {
		return false, "", err
	}
	b, ok, err := readMaybe(path)
	if err != nil || !ok {
		return false, "", err
	}
	y, err := parseHermes(b)
	if err != nil || y.entry < 0 {
		return false, "", err
	}

	var indent, command, home string
	var startsMCP bool
	lines := y.lines[y.entry+1 : y.eod]
	for i, l := range lines {
		if !significant(l) {
			continue
		}
		if indent == "" {
			indent = indentOf(l)
		}
		if v, ok := keyIs(strings.TrimSpace(l), "A2P2_HOME"); ok { // under env
			home = hermesString(v)
		}
		if indentOf(l) != indent {
			continue
		}
		if v, ok := keyIs(strings.TrimSpace(l), "command"); ok {
			command = hermesString(v)
		}
		if v, ok := keyIs(strings.TrimSpace(l), "args"); ok {
			startsMCP = hermesStartsMCP(v, lines[i+1:])
		}
	}
	return checkPinnedMCP(o, command, startsMCP, false, home)
}

func hermesString(v string) (s string) {
	if json.Unmarshal([]byte(v), &s) != nil {
		s = strings.Trim(v, "'")
	}
	return s
}

func hermesStartsMCP(v string, rest []string) bool {
	if v == "" {
		for _, line := range rest {
			if !significant(line) {
				continue
			}
			arg, ok := strings.CutPrefix(strings.TrimSpace(line), "- ")
			if !ok {
				return false
			}
			v, _, _ = strings.Cut(arg, " #")
			break
		}
	} else {
		list, ok := strings.CutPrefix(v, "[")
		if !ok {
			return false
		}
		v, _, _ = strings.Cut(list, ",")
		v = strings.TrimSuffix(strings.TrimSpace(v), "]")
	}
	switch strings.TrimSpace(v) {
	case "mcp", "'mcp'", `"mcp"`:
		return true
	}
	return false
}
