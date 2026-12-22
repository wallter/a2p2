package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

var mcpFiles = map[string][]string{
	"claude": {".claude.json"},
	"codex":  {".codex", "config.toml"},
	"agy":    {".gemini", "config", "mcp_config.json"},
}

const codexTable = "[mcp_servers.a2p2]"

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

func configFile(o Options, rel []string) (string, error) {
	if len(rel) > 0 && rel[0] == ".codex" {
		dir, err := envOr(o, "CODEX_HOME", ".codex")
		return filepath.Join(append([]string{dir}, rel[1:]...)...), err
	}
	if len(rel) > 0 && strings.HasPrefix(rel[0], ".claude") {
		in := rel
		if rel[0] == ".claude" {
			in = rel[1:]
		}
		if os.Getenv(claudeConfigDir) != "" && o.HomeDir == "" {
			dir, err := envOr(o, claudeConfigDir)
			return filepath.Join(append([]string{dir}, in...)...), err
		}
	}
	home, err := o.home()
	if err != nil {
		return "", err
	}
	return filepath.Join(append([]string{home}, rel...)...), nil
}

func codexConfig(o Options) (string, error) {
	return configFile(o, mcpFiles["codex"])
}

const codexByHand = "tool approval: a2p2 approves none; Codex's own rules decide which a2p2 tools ask first. " +
	"To run them without a prompt, set default_tools_approval_mode = \"approve\" under " + codexTable + " in %s (change that key if the table already has it; a second one makes the file invalid)"

var errChanged = errors.New("changed since a2p2 read it")

var beforeCheck = func(path string) {}

func writeGuarded(path string, b, was []byte, existed bool) error {
	return replaceFile(path, b, func(path string) error { return unchanged(path, was, existed) })
}

func removeGuarded(path string, was []byte) error {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := unchanged(path, was, true); err != nil {
		return err
	}
	return os.Remove(path)
}

func unchanged(path string, was []byte, existed bool) error {
	beforeCheck(path)
	cur, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist) && !existed:
		return nil
	case err == nil && existed && bytes.Equal(cur, was):
		return nil
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return err
	}
	return fmt.Errorf("%s %w, so a2p2 left it as it is; run the command again", path, errChanged)
}

func writeOwn(path string, b []byte) error {
	return replaceFile(path, b, nil)
}

func replaceFile(path string, b []byte, check func(path string) error) error {
	path, err := resolve(path)
	if err != nil {
		return err
	}
	mode := os.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".a2p2-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}

	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if check != nil {
		if err := check(path); err != nil {
			return err
		}
	}
	return os.Rename(tmp.Name(), path)
}

func checkMCPCommand(o Options, command string, startsMCP, disabled bool) (bool, string, error) {
	if disabled {
		return true, command, errDisabled
	}
	if command == o.Binary && !startsMCP {
		return true, command, errMCPArgs
	}
	return true, command, nil
}

var (
	errDisabled = errors.New("the a2p2 MCP server is disabled")
	errMCPArgs  = errors.New("the first argument must be the mcp subcommand")
)

func tomlStartsMCP(value string, rest []string) bool {
	v, ok := strings.CutPrefix(strings.TrimSpace(value), "[")
	if !ok {
		return false
	}
	for {
		v = strings.TrimSpace(v)
		if v != "" && !strings.HasPrefix(v, "#") {
			break
		}
		if len(rest) == 0 {
			return false
		}
		v, rest = rest[0], rest[1:]
	}
	if !strings.HasPrefix(v, `"`) && !strings.HasPrefix(v, "'") {
		return false
	}
	first, ok := tomlValue(v)
	return ok && first == "mcp"
}

func registered(name string, o Options) (found bool, command string, err error) {
	path, err := configFile(o, mcpFiles[name])
	if err != nil {
		return false, "", err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	if name == "codex" {
		lines := strings.Split(string(b), "\n")
		kind := tomlLines(lines)
		for i, l := range lines {
			if kind[i] != tomlHeader || tomlHeaderName(l) != codexTable {
				continue
			}
			var startsMCP, disabled bool
			for j := i + 1; j < len(lines); j++ {
				x := strings.TrimSpace(lines[j])
				if kind[j] == tomlHeader {
					break
				}
				if kind[j] == tomlInside {
					continue
				}
				if key, v, ok := tomlKey(x); ok && len(key) == 1 {
					switch key[0] {
					case "command":
						command, _ = tomlValue(v)
					case "args":
						startsMCP = tomlStartsMCP(v, lines[j+1:])
					case "enabled":
						raw, _, _ := strings.Cut(v, "#")
						disabled = strings.TrimSpace(raw) == "false"
					}
				}
			}
			return checkMCPCommand(o, command, startsMCP, disabled)
		}
		return false, "", nil
	}
	var doc struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return false, "", err
	}
	raw, ok := doc.MCPServers["a2p2"]
	if !ok {
		return false, "", nil
	}
	var server struct {
		Command  string   `json:"command"`
		Args     []string `json:"args"`
		Disabled bool     `json:"disabled"`
	}
	if err := json.Unmarshal(raw, &server); err != nil {
		return true, "", err
	}
	return checkMCPCommand(o, server.Command, len(server.Args) > 0 && server.Args[0] == "mcp", server.Disabled)
}
