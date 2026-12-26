// The a2p2 server in the JSON settings of OpenCode and Pi.

package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// jsonServers says where a settings file lists its MCP servers: at is the
// place a2p2 writes, and old one that an earlier form of the file used.
type jsonServers struct {
	name    string // of the harness
	at, old []string
	entry   func(o Options) map[string]any
	envKey  string // the entry's variables, where the server needs A2P2_HOME in them
}

func (s jsonServers) places() [][]string {
	if s.old == nil {
		return [][]string{s.at}
	}
	return [][]string{s.at, s.old}
}

// jsonDoc reads a settings file, which may have comments and trailing commas.
func jsonDoc(b []byte) (map[string]any, error) {
	doc := map[string]any{}
	plain := blank(b)
	if len(bytes.TrimSpace(plain)) == 0 {
		return doc, nil
	}
	d := json.NewDecoder(bytes.NewReader(plain))
	d.UseNumber()
	if err := d.Decode(&doc); err != nil {
		return nil, fmt.Errorf("it is not a JSON object (%w), so a2p2 will not touch it", err)
	}
	if doc == nil || !json.Valid(plain) {
		return nil, errors.New("it is not a JSON object, so a2p2 will not touch it")
	}
	return doc, nil
}

var errKeepsComments = errors.New("a2p2 cannot edit it without losing something you wrote there")

// rewrite puts doc into the text b. Where b has comments or trailing commas, it
// refuses what would drop one.
func rewrite(b []byte, doc map[string]any) ([]byte, error) {
	out, ok := merged(b, encodeJSON(doc))
	switch {
	case ok && sameComments(b, out):
		return out, nil
	case json.Valid(b) || len(bytes.TrimSpace(b)) == 0:
		return encodeJSON(doc), nil
	}
	return nil, errKeepsComments
}

// byHand is err with what the person can do instead.
func (s jsonServers) byHand(err error, o Options) error {
	entry, _ := json.Marshal(s.entry(o))
	return Lines(fmt.Errorf("%w\nFix that, or add this under %q yourself:\n  \"a2p2\": %s\nThen run: a2p2 install %s (it adds the plugin)",
		err, strings.Join(s.at, "."), entry, s.name))
}

// object finds the object at a path. With make it adds what is missing.
func object(doc map[string]any, path []string, add bool) (map[string]any, error) {
	for _, key := range path {
		next, ok := doc[key].(map[string]any)
		if _, there := doc[key]; there && !ok {
			return nil, fmt.Errorf("%q in the settings file is not an object; a2p2 will not touch it", key)
		} else if !there {
			if !add {
				return nil, nil
			}
			next = map[string]any{}
			doc[key] = next
		}
		doc = next
	}
	return doc, nil
}

// take removes the a2p2 entries and the objects that this leaves empty, but for
// those keep names. It returns the entries as a document that holds nothing
// else.
func (s jsonServers) take(doc map[string]any, keep func(path []string) bool) (taken map[string]any, err error) {
	taken = map[string]any{}
	for _, place := range s.places() {
		servers, err := object(doc, place, false)
		if err != nil {
			return nil, err
		}
		entry, ok := servers["a2p2"]
		if !ok {
			continue
		}
		to, _ := object(taken, place, true)
		to["a2p2"] = entry
		delete(servers, "a2p2")
		for n := len(place); n > 0; n-- {
			if in, _ := object(doc, place[:n], false); len(in) > 0 || keep != nil && keep(place[:n]) {
				break
			}
			parent, _ := object(doc, place[:n-1], false)
			delete(parent, place[n-1])
		}
	}
	return taken, nil
}

func (s jsonServers) add(b []byte, o Options) ([]byte, error) {
	out, err := s.added(b, o)
	if err != nil {
		return nil, s.byHand(err, o)
	}
	return out, nil
}

func (s jsonServers) added(b []byte, o Options) ([]byte, error) {
	doc, err := jsonDoc(b)
	if err != nil {
		return nil, err
	}
	if _, err := s.take(doc, nil); err != nil {
		return nil, err
	}
	servers, err := object(doc, s.at, true)
	if err != nil {
		return nil, err
	}
	servers["a2p2"] = s.entry(o)
	return rewrite(b, doc)
}

func (s jsonServers) del(b []byte) ([]byte, bool, error) {
	doc, err := jsonDoc(b)
	if err != nil {
		return nil, false, err
	}
	taken, err := s.take(doc, func(path []string) bool { return holdsComments(b, path) })
	if err != nil || len(taken) == 0 {
		return b, false, err
	}
	out, err := rewrite(b, doc)
	if err != nil {
		err = fmt.Errorf("%w: remove the a2p2 entry yourself, then run: a2p2 uninstall %s", err, s.name)
	}
	return out, true, err
}

func (s jsonServers) prior(b []byte) (bool, string, error) {
	doc, err := jsonDoc(b)
	if err != nil {
		return false, "", err
	}
	taken, err := s.take(doc, nil)
	if err != nil || len(taken) == 0 {
		return false, "", err
	}
	out, err := json.Marshal(taken)
	return true, string(out), err
}

// put puts back what prior returned. A record of an a2p2 before D214 holds the
// bare entry, which was in the older place.
func (s jsonServers) put(b []byte, prior string) ([]byte, error) {
	doc, err := jsonDoc(b)
	if err != nil {
		return nil, err
	}
	was, err := jsonDoc([]byte(prior))
	if err != nil {
		return nil, fmt.Errorf("the recorded a2p2 entry is not JSON; put it back yourself: %s", prior)
	}
	places := s.places()
	if _, ok := was[s.at[0]]; !ok {
		last := places[len(places)-1]
		wrapped := map[string]any{}
		to, _ := object(wrapped, last, true)
		to["a2p2"] = was
		was = wrapped
	}
	for _, place := range places {
		from, err := object(was, place, false)
		if err != nil {
			return nil, err
		}
		if entry, ok := from["a2p2"]; ok {
			to, err := object(doc, place, true)
			if err != nil {
				return nil, err
			}
			to["a2p2"] = entry
		}
	}
	return rewrite(b, doc)
}

// empty reports whether nothing of the person's is in the file.
func (s jsonServers) empty(b []byte) bool {
	doc, err := jsonDoc(b)
	delete(doc, "$schema") // OpenCode adds it
	_, comments := scanJSONC(b)
	return err == nil && len(doc) == 0 && len(comments) == 0
}

// find reads the entry in one text.
func (s jsonServers) find(b []byte, o Options) (found bool, command string, err error) {
	doc, err := jsonDoc(b)
	if err != nil {
		return false, "", err
	}
	for _, place := range s.places() {
		servers, err := object(doc, place, false)
		if err != nil {
			return false, "", err
		}
		raw, ok := servers["a2p2"]
		if !ok {
			continue
		}
		entry, _ := raw.(map[string]any)
		words, _ := entry["command"].([]any)
		if _, list := s.entry(o)["command"].([]any); !list { // command and args apart
			args, _ := entry["args"].([]any)
			words = slices.Concat([]any{entry["command"]}, args)
		}
		if len(words) > 0 {
			command, _ = words[0].(string)
		}
		off := entry["enabled"] == false || entry["disabled"] == true
		startsMCP := len(words) > 1 && words[1] == "mcp"
		if s.envKey == "" {
			return checkMCPCommand(o, command, startsMCP, off)
		}
		env, _ := entry[s.envKey].(map[string]any)
		home, _ := env["A2P2_HOME"].(string)
		return checkPinnedMCP(o, command, startsMCP, off, home)
	}
	return false, "", nil
}
