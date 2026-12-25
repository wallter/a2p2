// The a2p2 server in the JSON settings of OpenCode and Pi.

package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
)

// jsonServers says where a settings file lists its MCP servers: at is the
// place a2p2 writes, and old one that an earlier form of the file used.
type jsonServers struct {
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

func jsonDoc(b []byte) (map[string]any, error) {
	doc := map[string]any{}
	if len(bytes.TrimSpace(b)) == 0 {
		return doc, nil
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(&doc); err != nil || doc == nil || !json.Valid(b) {
		return nil, fmt.Errorf("the settings file is not a plain JSON object (%v); a2p2 will not touch it. Add the a2p2 server yourself, or move the file", err)
	}
	return doc, nil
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

// take removes the a2p2 entries and the objects that this leaves empty. It
// returns them as a document that holds nothing else.
func (s jsonServers) take(doc map[string]any) (taken map[string]any, err error) {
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
			if in, _ := object(doc, place[:n], false); len(in) > 0 {
				break
			}
			parent, _ := object(doc, place[:n-1], false)
			delete(parent, place[n-1])
		}
	}
	return taken, nil
}

func (s jsonServers) add(b []byte, o Options) ([]byte, error) {
	doc, err := jsonDoc(b)
	if err != nil {
		return nil, err
	}
	if _, err := s.take(doc); err != nil {
		return nil, err
	}
	servers, err := object(doc, s.at, true)
	if err != nil {
		return nil, err
	}
	servers["a2p2"] = s.entry(o)
	return keepLayout(b, encodeJSON(doc)), nil
}

func (s jsonServers) del(b []byte) ([]byte, bool, error) {
	doc, err := jsonDoc(b)
	if err != nil {
		return nil, false, err
	}
	taken, err := s.take(doc)
	if err != nil || len(taken) == 0 {
		return b, false, err
	}
	return keepLayout(b, encodeJSON(doc)), true, nil
}

func (s jsonServers) prior(b []byte) (bool, string, error) {
	doc, err := jsonDoc(b)
	if err != nil {
		return false, "", err
	}
	taken, err := s.take(doc)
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
	return keepLayout(b, encodeJSON(doc)), nil
}

// empty reports whether nothing of the person's is in the file.
func (s jsonServers) empty(b []byte) bool {
	doc, err := jsonDoc(b)
	delete(doc, "$schema") // OpenCode adds it
	return err == nil && len(doc) == 0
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
