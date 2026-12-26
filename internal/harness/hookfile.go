package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/core"
)

// claudeHook is one hook of a settings file's entry, in Codex too.
type claudeHook struct {
	Type, Command      string
	Timeout            int
	AsyncRewake, Async bool
}

func claudeHooks(entry json.RawMessage) []claudeHook {
	var e struct{ Hooks []claudeHook }
	_ = json.Unmarshal(entry, &e)
	return e.Hooks
}

// ourCommands returns the commands of a file's a2p2 hooks of an event that fit.
func (h *hookFile) ourCommands(event string, fits func(claudeHook) bool) (found []string) {
	entries, _ := h.array(event)
	for _, e := range entries {
		for _, hook := range claudeHooks(e) {
			if isOurs(h.spec.name, hook.Command) && fits(hook) {
				found = append(found, hook.Command)
			}
		}
	}
	return found
}

type events = map[string]json.RawMessage

type hookFile struct {
	path    string
	spec    spec
	existed bool
	orig    []byte
	doc     map[string]json.RawMessage
	evs     events
}

func loadHooks(name string, o Options) (*hookFile, error) {
	sp, ok := specs[name]
	if !ok {
		return nil, fmt.Errorf("unknown harness %q (want one of %s)", name, strings.Join(Names, ", "))
	}
	path, err := configFile(o, sp.file)
	if err != nil {
		return nil, err
	}
	return loadHookFile(path, sp)
}

func loadHookFile(path string, sp spec) (*hookFile, error) {
	h := &hookFile{path: path, spec: sp, doc: map[string]json.RawMessage{}}
	var err error
	h.orig, err = os.ReadFile(h.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		h.existed = true
		if len(bytes.TrimSpace(h.orig)) > 0 {
			if err := json.Unmarshal(h.orig, &h.doc); err != nil || h.doc == nil {
				return nil, fmt.Errorf("%s is not a valid JSON object (%v); fix or move it, a2p2 will not touch it", h.path, err)
			}
		}
	}
	h.evs = h.doc
	if !sp.named {
		h.evs = events{}
		if raw, ok := h.doc["hooks"]; ok {
			if err := json.Unmarshal(raw, &h.evs); err != nil || h.evs == nil {
				return nil, fmt.Errorf("%s: \"hooks\" is not an object; a2p2 will not touch it", h.path)
			}
		}
	}
	return h, nil
}

func (h *hookFile) array(event string) ([]json.RawMessage, error) {
	raw, ok := h.evs[event]
	if !ok {
		return nil, nil
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, fmt.Errorf("%s: hooks.%s is not an array; a2p2 will not touch it", h.path, event)
	}
	return arr, nil
}

func (h *hookFile) set(event string, want bool, o Options) (bool, error) {
	arr, err := h.array(event)
	if err != nil {
		return false, err
	}
	cmd, entry := h.entry(event, o)
	var keep []json.RawMessage
	changed, current := false, false
	for _, e := range arr {
		cs := commands(e)
		ours, other := 0, 0
		for _, c := range cs {
			if isOurs(h.spec.name, c) {
				ours++
			} else {
				other++
			}
		}
		switch {
		case ours == 0:
			keep = append(keep, e)
		case want && !current && ours == 1 && other == 0 && cs[0] == cmd && h.works(event, e):
			current = true
			keep = append(keep, e)
		case other == 0:
			changed = true
		default:
			var m map[string]json.RawMessage
			var inner []json.RawMessage
			if json.Unmarshal(e, &m) != nil || json.Unmarshal(m["hooks"], &inner) != nil {
				keep = append(keep, e)
				continue
			}
			var rest []json.RawMessage
			for _, ih := range inner {
				if cs := commands(ih); len(cs) == 0 || !isOurs(h.spec.name, cs[0]) {
					rest = append(rest, ih)
				}
			}
			m["hooks"], _ = json.Marshal(rest)
			ne, _ := json.Marshal(m)
			keep = append(keep, ne)
			changed = true
		}
	}
	if want && !current {
		b, _ := json.Marshal(entry)
		keep = append(keep, b)
		changed = true
	}
	if !changed {
		return false, nil
	}
	if len(keep) == 0 {
		delete(h.evs, event)
	} else {
		h.evs[event], _ = json.Marshal(keep)
	}
	return true, nil
}

// works reports whether our entry of an event has all that a waiting hook needs.
func (h *hookFile) works(event string, entry json.RawMessage) bool {
	switch {
	case slices.Contains(h.spec.wake, event):
		return slices.ContainsFunc(claudeHooks(entry), h.canWake)
	case event == h.spec.asks:
		return slices.ContainsFunc(claudeHooks(entry), h.canAsk)
	}
	return true
}

func (h *hookFile) encode() ([]byte, error) {
	if !h.spec.named {
		if len(h.evs) == 0 {
			delete(h.doc, "hooks")
		} else {
			h.doc["hooks"], _ = json.Marshal(h.evs)
		}
	}
	b, err := core.MarshalJSONIndentNoEscape(h.doc)
	if err != nil {
		return nil, err
	}
	return keepLayout(h.orig, b), nil
}

func (h *hookFile) realPath() string {
	if r, err := filepath.EvalSymlinks(h.path); err == nil {
		return r
	}
	return h.path
}

func (h *hookFile) write(record bool) error {
	b, err := h.encode()
	if err != nil {
		return err
	}
	if err := saveRecorded(h.realPath(), h.existed, h.orig, b, record); err != nil {
		return err
	}
	h.orig, h.existed = b, true
	return nil
}

func (h *hookFile) restore(dry bool) ([]string, error) {
	cur, err := h.encode()
	if err != nil {
		return nil, err
	}
	return restoreRecorded(h.realPath(), cur, h.orig, h.existed, len(h.doc) == 0, same, dry)
}

func same(a, b []byte) bool {
	orEmpty := func(b []byte) []byte {
		if len(bytes.TrimSpace(b)) == 0 {
			return []byte("{}")
		}
		return b
	}
	return sameJSON(orEmpty(a), orEmpty(b)) && sameComments(a, b)
}

// entry is what a2p2 writes into the array of event, and its command.
func (h *hookFile) entry(event string, o Options) (cmd string, entry any) {
	cmd = hookCmd(h.spec.name, event, o)
	obj := map[string]any{"type": "command", "command": cmd, "timeout": 5}
	if slices.Contains(h.spec.wake, event) {
		cmd = wakeExec + hookCmd(h.spec.name, wakeEvent, o)
		obj = map[string]any{"type": "command", "command": cmd, "timeout": waitHookSeconds, "asyncRewake": true}
		if h.spec.name == "codex" {
			delete(obj, "asyncRewake")
			obj["async"] = true
		}
	}
	if event == h.spec.asks {
		cmd = wakeExec + cmd
		obj["command"], obj["timeout"] = cmd, waitHookSeconds
	}
	if !h.spec.named {
		return cmd, map[string]any{"hooks": []any{obj}}
	}
	return cmd, obj
}

// preview shows a dry run the entries and says what they do.
func (h *hookFile) preview(events []string, o Options) []string {
	var lines []string
	for _, event := range events {
		_, entry := h.entry(event, o)
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(entry)
		lines = append(lines, "  "+event+": "+strings.TrimSpace(b.String()))
	}
	does := "The " + h.spec.first + " hook tells the agent of unread mail when a turn starts."
	if len(h.spec.wake) > 0 {
		does += " The wake hook waits while the session is idle and starts a turn when mail arrives (\"wake\": \"off\" in a2p2's config.json turns that off)."
	}
	if h.spec.asks != "" {
		does += " The " + h.spec.asks + " hook lets you answer a permission prompt from the a2p2 page or from another computer that you gave the right to; it decides nothing by itself."
	}
	return append(lines, does)
}
