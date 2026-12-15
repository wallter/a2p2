package harness

// The OpenCode adapter's config file: the JSON and JSONC machinery
// it edits by, and every edit of the a2p2 key.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
)

// --- OpenCode ---

// OpenCode (seen with 1.18.30) merges ~/.config/opencode/opencode.json and
// opencode.jsonc, the second of which it creates itself on first run.
// a2p2 edits only opencode.json, which must be plain JSON, and sets the
// one key mcp.a2p2. OpenCode adds a "$schema" key to a config file that
// lacks one, so a file holding only that counts as empty.
var opencodeAdapter = fileAdapter{
	cli:   "opencode",
	path:  func(o Options) (string, error) { return opencodeFile(o, "opencode.json") },
	what:  "MCP server",
	add:   opencodeAdd,
	del:   opencodeDel,
	prior: opencodePrior,
	put:   opencodePut,
	empty: func(b []byte) bool { d, err := jsonDoc(b, ""); return err == nil && len(withoutSchema(d)) == 0 },
	same:  same,
	find:  opencodeFind,
	notes: []string{"no hook: OpenCode has no turn-start hook a2p2 uses; the a2p2 tool descriptions tell the model to call inbox",
		"tool approval: a2p2 approves none, but OpenCode's default agent runs every tool, a2p2's send included, without asking; its \"permission\" setting decides"},
}

func opencodeFile(o Options, file string) (string, error) {
	dir, err := envOr(o, "XDG_CONFIG_HOME", ".config")
	return filepath.Join(dir, "opencode", file), err
}

func withoutSchema(d map[string]json.RawMessage) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for k, v := range d {
		if k != "$schema" {
			out[k] = v
		}
	}
	return out
}

// jsonDoc parses a JSON object; an empty file is an empty object.
func jsonDoc(b []byte, path string) (map[string]json.RawMessage, error) {
	d := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(b)) == 0 {
		return d, nil
	}
	if err := json.Unmarshal(b, &d); err != nil || d == nil {
		return nil, fmt.Errorf("%s is not a plain JSON object (%v); a2p2 will not touch it. Add the a2p2 entry yourself, or move the file", path, err)
	}
	return d, nil
}

func encodeJSON(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
	return buf.Bytes()
}

func opencodeEntry(o Options) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"type": "local", "command": []string{o.Binary, "mcp", "--harness", "opencode"}, "enabled": true})
	return b
}

func opencodeServers(d map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	m := map[string]json.RawMessage{}
	if raw, ok := d["mcp"]; ok {
		if err := json.Unmarshal(raw, &m); err != nil || m == nil {
			return nil, errors.New("opencode.json: \"mcp\" is not an object; a2p2 will not touch it")
		}
	}
	return m, nil
}

func opencodeAdd(b []byte, o Options) ([]byte, error) {
	d, err := jsonDoc(b, "opencode.json")
	if err != nil {
		return nil, err
	}
	m, err := opencodeServers(d)
	if err != nil {
		return nil, err
	}
	want := opencodeEntry(o)
	if cur, ok := m["a2p2"]; ok && same(cur, want) {
		return b, nil
	}
	return opencodeWith(d, m, want)
}

// opencodeWith sets (or with nil, removes) mcp.a2p2 and checks the result
// parses back with every other key and server unchanged.
func opencodeWith(d, m map[string]json.RawMessage, entry json.RawMessage) ([]byte, error) {
	if entry != nil {
		m["a2p2"] = entry
	} else {
		delete(m, "a2p2")
	}
	if len(m) == 0 {
		delete(d, "mcp")
	} else {
		d["mcp"], _ = json.Marshal(m)
	}
	out := encodeJSON(d)
	d2, err := jsonDoc(out, "the computed opencode.json")
	if err == nil {
		var m2 map[string]json.RawMessage
		m2, err = opencodeServers(d2)
		for k, v := range d {
			if k != "mcp" && !same(v, d2[k]) {
				err = errors.New("lost key " + k)
			}
		}
		for k, v := range m {
			if !same(v, m2[k]) {
				err = errors.New("lost server " + k)
			}
		}
		if len(d2) != len(d) || len(m2) != len(m) {
			err = errors.New("extra keys")
		}
	}
	if err != nil {
		return nil, fmt.Errorf("a2p2 computed an opencode.json it cannot read back (%v); nothing was written", err)
	}
	return out, nil
}

func opencodePrior(b []byte) (bool, string, error) {
	d, err := jsonDoc(b, "opencode.json")
	if err != nil {
		return false, "", err
	}
	m, err := opencodeServers(d)
	if err != nil {
		return false, "", err
	}
	e, ok := m["a2p2"]
	return ok, string(e), nil
}

func opencodePut(b []byte, prior string) ([]byte, error) {
	d, err := jsonDoc(b, "opencode.json")
	if err != nil {
		return nil, err
	}
	m, err := opencodeServers(d)
	if err != nil {
		return nil, err
	}
	if !json.Valid([]byte(prior)) {
		return nil, errors.New("the recorded a2p2 entry is not JSON; put it back yourself: " + prior)
	}
	return opencodeWith(d, m, json.RawMessage(prior))
}

func opencodeDel(b []byte) ([]byte, bool, error) {
	d, err := jsonDoc(b, "opencode.json")
	if err != nil {
		return nil, false, err
	}
	m, err := opencodeServers(d)
	if err != nil {
		return nil, false, err
	}
	if _, ok := m["a2p2"]; !ok {
		return b, false, nil
	}
	out, err := opencodeWith(d, m, nil)
	return out, true, err
}

// opencodeFind looks in both files OpenCode reads; opencode.jsonc may hold
// comments and trailing commas, which are removed before parsing.
func opencodeFind(o Options) (bool, string, error) {
	for _, f := range []string{"opencode.json", "opencode.jsonc"} {
		path, err := opencodeFile(o, f)
		if err != nil {
			return false, "", err
		}
		b, ok, err := readMaybe(path)
		if err != nil || !ok {
			if err != nil {
				return false, "", err
			}
			continue
		}
		d, err := jsonDoc(stripJSONC(b), path)
		if err != nil {
			return false, "", err
		}
		m, err := opencodeServers(d)
		if err != nil {
			return false, "", err
		}
		raw, ok := m["a2p2"]
		if !ok {
			continue
		}
		var e struct {
			Command []string `json:"command"`
			Enabled *bool    `json:"enabled"`
		}
		if err := json.Unmarshal(raw, &e); err != nil {
			return true, "", err
		}
		var cmd string
		if len(e.Command) > 0 {
			cmd = e.Command[0]
		}
		return checkMCPCommand(o, cmd, len(e.Command) > 1 && e.Command[1] == "mcp", e.Enabled != nil && !*e.Enabled)
	}
	return false, "", nil
}

// stripJSONC removes // and /* */ comments and trailing commas outside
// strings, for reading only.
func stripJSONC(b []byte) []byte {
	var out []byte
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case c == '"':
			j := i + 1
			for j < len(b) && b[j] != '"' {
				if b[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(b) {
				j = len(b) - 1
			}
			out = append(out, b[i:j+1]...)
			i = j
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				i++
			}
			i--
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			end := bytes.Index(b[i+2:], []byte("*/"))
			if end < 0 {
				return out
			}
			i += end + 3
		case c == '}' || c == ']':
			k := len(out) - 1
			for k >= 0 && (out[k] == ' ' || out[k] == '\t' || out[k] == '\n' || out[k] == '\r') {
				k--
			}
			if k >= 0 && out[k] == ',' {
				out = append(out[:k], out[k+1:]...)
			}
			out = append(out, c)
		default:
			out = append(out, c)
		}
	}
	return out
}
