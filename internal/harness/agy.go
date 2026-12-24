package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

// Antigravity's hooks.json maps a hook name to its events:
// {"a2p2":{"PreInvocation":[handler]}}. An event at the top level, which an
// earlier a2p2 wrote, makes agy reject the whole file (docs/HARNESSES.md).

const agyHook = "a2p2"

// StoppedEvent names the hook at the end of a turn. It says nothing, and only
// ends the wait for mail after the person stopped the agent (cmd/a2p2/hookagy.go).
const StoppedEvent = "Stopped"

// AgyCall is what an agy hook is told on stdin, as far as a wake needs it.
type AgyCall struct {
	Conversation string
	Workspaces   []string
	TurnStart    bool // the first model call of a turn
	Canceled     bool // the person stopped the turn
}

func ReadAgyCall(stdin []byte) AgyCall {
	var in struct {
		Conversation string   `json:"conversationId"`
		Workspaces   []string `json:"workspacePaths"`
		Invocation   any      `json:"invocationNum"`
		Reason       string   `json:"terminationReason"`
	}
	if json.Unmarshal(stdin, &in) != nil {
		return AgyCall{}
	}
	return AgyCall{in.Conversation, in.Workspaces, turnStart(in.Invocation), in.Reason == "USER_CANCELED"}
}

// jsonObject reports whether raw is an object, and returns its members.
func jsonObject(raw json.RawMessage) (events, bool) {
	var m events
	return m, json.Unmarshal(raw, &m) == nil && m != nil
}

func jsonArray(raw json.RawMessage) bool {
	return bytes.HasPrefix(bytes.TrimSpace(raw), []byte("["))
}

// place is set for every place h's file can hold a2p2's entry for event. Where
// hooks are named, want asks for it under the hook named a2p2 and nowhere else.
func (h *hookFile) place(name, event string, want bool, o Options) (changed bool, err error) {
	if !h.spec.named {
		return h.set(name, event, want, o)
	}
	defer func() { h.evs = h.doc }()
	if jsonArray(h.doc[event]) {
		h.evs = h.doc
		if changed, err = h.set(name, event, false, o); err != nil {
			return false, err
		}
	}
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
		c, err := h.set(name, event, mine, o)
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

// namedHook returns a2p2's command for the turn-start event in a file of named
// hooks, and what stops agy from running it with the way to mend that.
func (h *hookFile) namedHook(name string) (cmd, problem, fix string) {
	ours := func(raw json.RawMessage) (found string) {
		var arr []json.RawMessage
		_ = json.Unmarshal(raw, &arr)
		for _, e := range arr {
			for _, c := range commands(e) {
				if isOurs(name, c) {
					found = c
				}
			}
		}
		return found
	}
	disabled := false
	for _, key := range slices.Sorted(maps.Keys(h.doc)) {
		evs, ok := jsonObject(h.doc[key])
		if !ok {
			continue
		}
		if c := ours(evs[h.spec.first]); c != "" && (cmd == "" || key == agyHook) {
			cmd, disabled = c, string(evs["enabled"]) == "false"
		}
	}
	if flat := ours(h.doc[h.spec.first]); flat != "" {
		return flat, "the hook in " + h.path + " is in the old form, which agy rejects: it runs no hook from that file", "a2p2 install " + name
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
