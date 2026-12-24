package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

// Antigravity's hooks.json maps a hook name to its events:
// {"a2p2":{"PreInvocation":[handler]}}. An event at the top level makes agy
// reject the whole file (docs/HARNESSES.md).

const agyHook = "a2p2"

var agySpec = spec{
	name:    "agy",
	file:    []string{".gemini", "config", "hooks.json"},
	mcpFile: []string{".gemini", "config", "mcp_config.json"},
	first:   "PreInvocation",
	named:   true,
}

// jsonObject reports whether raw is an object, and returns its members.
func jsonObject(raw json.RawMessage) (events, bool) {
	var m events
	return m, json.Unmarshal(raw, &m) == nil && m != nil
}

// place is set for every place h's file can hold a2p2's entry for event. Where
// hooks are named, want asks for it under the hook named a2p2 and nowhere else.
func (h *hookFile) place(event string, want bool, o Options) (changed bool, err error) {
	if !h.spec.named {
		return h.set(event, want, o)
	}
	defer func() { h.evs = h.doc }()
	keys := slices.Collect(maps.Keys(h.doc))
	if _, ok := h.doc[agyHook]; !ok && want {
		keys = append(keys, agyHook)
	}
	for _, key := range keys {
		raw, ok := h.doc[key]
		evs, object := jsonObject(raw)
		mine := want && key == agyHook
		switch {
		case !ok:
			evs = events{}
		case !object && mine:
			return false, fmt.Errorf("%s: %q is not an object; a2p2 will not touch it", h.path, key)
		case !object:
			continue
		}
		h.evs = evs
		c, err := h.set(event, mine, o)
		if err != nil && mine {
			return false, err
		}
		if err != nil || !c {
			continue
		}
		changed = true
		// A switch someone set on the hook stays, so only an empty hook goes.
		if len(evs) == 0 {
			delete(h.doc, key)
		} else {
			h.doc[key], _ = json.Marshal(evs)
		}
	}
	return changed, nil
}

// rejected lists the top-level keys that are not hooks, so that agy loads
// nothing from the file.
func (h *hookFile) rejected() (keys []string) {
	for key, raw := range h.doc {
		if _, ok := jsonObject(raw); !ok && string(raw) != "null" {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

func (h *hookFile) rejection() string {
	keys := h.rejected()
	if !h.spec.named || len(keys) == 0 {
		return ""
	}
	return fmt.Sprintf("agy rejects all of %s, so it runs no hook, a2p2's included: not a named hook at the top level: %s",
		h.path, strings.Join(keys, ", "))
}

const rejectionFix = "move each of them under a hook name, as in {\"NAME\":{\"PreInvocation\":[...]}}"

func jsonList(raw json.RawMessage) (list []json.RawMessage) {
	_ = json.Unmarshal(raw, &list)
	return list
}

// namedHook returns a2p2's command for the turn-start event in a file of named
// hooks, and what stops agy from running it with the way to mend that.
func (h *hookFile) namedHook() (cmd, problem, fix string) {
	disabled := false
	for _, key := range slices.Sorted(maps.Keys(h.doc)) {
		evs, ok := jsonObject(h.doc[key])
		if !ok {
			continue
		}
		if c := ourCommand(h.spec.name, jsonList(evs[h.spec.first])); c != "" && (cmd == "" || key == agyHook) {
			cmd, disabled = c, string(evs["enabled"]) == "false"
		}
	}
	switch {
	case cmd != "" && h.rejection() != "":
		return cmd, h.rejection(), rejectionFix
	case disabled:
		return cmd, "the a2p2 hook is disabled (\"enabled\": false) in " + h.path, "Set it to true if you want the hook."
	}
	return cmd, "", ""
}

// HookOutput returns the writer for one hook run and the function that ends
// it. agy expects a JSON object from every run, so a silent one answers {};
// the other harnesses take empty output.
func HookOutput(name string, w io.Writer) (out io.Writer, end func()) {
	if name != "agy" {
		return w, func() {}
	}
	o := &answered{w: w}
	return o, func() {
		if !o.wrote {
			_, _ = io.WriteString(w, "{}\n")
		}
	}
}

type answered struct {
	w     io.Writer
	wrote bool
}

func (a *answered) Write(p []byte) (int, error) {
	a.wrote = a.wrote || len(p) > 0
	return a.w.Write(p)
}
