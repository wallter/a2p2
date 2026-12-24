package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wallter/a2p2/internal/daemon"
)

type record struct {
	Harness string `json:"harness"`
	File    string `json:"file"`
	Had     bool   `json:"had"`
	Prior   string `json:"prior,omitempty"`

	Made []string `json:"made,omitempty"` // folders made for the plugin
}

func (o Options) stateDir(checkHome bool) (string, error) {
	if o.StateDir != "" {
		return o.StateDir, nil
	}
	var root string
	if h := os.Getenv("A2P2_HOME"); h != "" {
		root = h
	} else {
		home, err := o.home()
		if err != nil {
			return "", err
		}
		root = filepath.Join(home, ".a2p2")
	}
	if checkHome {
		if err := daemon.CheckHome(root); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return filepath.Join(root, "installs"), nil
}

func recordPath(name string, o Options, checkHome bool) (string, error) {
	d, err := o.stateDir(checkHome)
	return filepath.Join(d, recordKey(name, o)+".json"), err
}

func loadRecord(name string, o Options) (*record, error) {
	p, err := recordPath(name, o, false)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r record
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%s is not a valid install record (%v); move it aside to continue", p, err)
	}
	return &r, nil
}

// check refuses an uninstall where the harness uses another file than the one
// the record names, so that nothing is removed or put back in the wrong one.
func (r *record) check(file string, o Options) error {
	real := func(p string) string {
		p = realFolder(p)
		if p, err := resolve(p); err == nil {
			return p
		}
		return p
	}
	if filepath.IsAbs(r.File) && real(r.File) == real(file) {
		return nil
	}
	p, _ := recordPath(r.Harness, o, false)
	return fmt.Errorf("a2p2 installed into %s, but %s uses %s here; nothing was changed. Run uninstall with the settings folder "+
		"that install had, or, if that is gone, move %s aside", r.File, r.Harness, file, p)
}

// realFolder is p with the links in the path of its folder resolved, but not p
// itself. A file that install creates is recorded as it was named, and has
// another spelling once it is there and can be resolved.
func realFolder(p string) string {
	if dir, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		return filepath.Join(dir, filepath.Base(p))
	}
	return p
}

func saveRecord(r *record, o Options) error {
	p, err := recordPath(r.Harness, o, true)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(r, "", "  ")
	return writeOwn(p, append(b, '\n'))
}

func dropRecord(name string, o Options) error {
	p, err := recordPath(name, o, false)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = os.Remove(filepath.Dir(p))
	return nil
}

func noRecord(name string, o Options) string {
	p, _ := recordPath(name, o, false)
	return "no install record at " + p + ": a2p2 did not install into " + name +
		" from this state directory, so it removed nothing. Remove an entry named a2p2 yourself if it is a2p2's"
}

func cliEntry(name string, o Options) (path string, had bool, prior string, err error) {
	path, err = configFile(o, mcpFiles[name])
	if err != nil {
		return "", false, "", err
	}
	b, ok, err := readMaybe(path)
	if err != nil || !ok {
		return path, false, "", err
	}
	if name == "codex" {
		_, table := codexTables(string(b))
		return path, table != "", table, nil
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return path, false, "", nil
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(b, &doc) != nil {
		return path, false, "", fmt.Errorf("%s is not a JSON object; a2p2 will not install over it", path)
	}
	var servers map[string]json.RawMessage
	if raw := bytes.TrimSpace(doc["mcpServers"]); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return path, false, "", fmt.Errorf("%s has a non-object mcpServers; a2p2 will not install over it", path)
		}
	}
	if e, ok := servers["a2p2"]; ok {
		return path, true, string(e), nil
	}
	return path, false, "", nil
}

func isCodexA2P2Header(l string) bool {
	t := tomlHeaderName(l)
	return t == codexTable || strings.HasPrefix(t, "[mcp_servers.a2p2.")
}

func codexTables(s string) (rest, table string) {
	var keep, ours []string
	in := false
	lines := strings.SplitAfter(s, "\n")
	kind := tomlLines(lines)
	for i, l := range lines {
		if kind[i] == tomlHeader {
			in = isCodexA2P2Header(l)
		}
		switch {
		case in:
			ours = append(ours, l)
		default:
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, ""), strings.Join(ours, "")
}

func putBackCLIEntry(name string, r *record) error {
	b, ok, err := readMaybe(r.File)
	if err != nil {
		return err
	}
	if name == "codex" {
		s := string(b)
		rest, _ := codexTables(s)
		if rest = strings.TrimRight(rest, "\n"); rest != "" {
			rest += "\n\n"
		}
		return writeGuarded(r.File, []byte(rest+r.Prior), b, ok)
	}
	if !json.Valid([]byte(r.Prior)) {
		return fmt.Errorf("install record for %s has invalid JSON prior entry; refusing to modify %s", name, r.File)
	}
	doc := map[string]json.RawMessage{}
	if ok && len(bytes.TrimSpace(b)) > 0 {
		if err := json.Unmarshal(b, &doc); err != nil || doc == nil {
			return fmt.Errorf("%s is no longer a JSON object; put this back as mcpServers.a2p2 yourself: %s", r.File, r.Prior)
		}
	}
	servers := map[string]json.RawMessage{}
	if raw := bytes.TrimSpace(doc["mcpServers"]); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return fmt.Errorf("%s has a non-object mcpServers; put this back as mcpServers.a2p2 yourself: %s", r.File, r.Prior)
		}
	}
	servers["a2p2"] = json.RawMessage(r.Prior)
	encoded, err := json.Marshal(servers)
	if err != nil {
		return fmt.Errorf("could not encode mcpServers for %s: %w", r.File, err)
	}
	doc["mcpServers"] = encoded
	if !ok {
		if err := os.MkdirAll(filepath.Dir(r.File), 0o700); err != nil {
			return err
		}
	}
	return writeGuarded(r.File, keepLayout(b, encodeJSON(doc)), b, ok)
}

func resolve(path string) (string, error) {
	st, err := os.Lstat(path)
	if err != nil || st.Mode()&os.ModeSymlink == 0 {
		return path, nil
	}
	r, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("%s is a symlink to a missing file; a2p2 will not replace the link. Fix or remove it, then run again", path)
	}
	return r, nil
}
