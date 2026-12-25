package sessions

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/wallter/a2p2/internal/prompts"
)

// PromptSources are the programs whose permission prompts are read and answered
// through the servers that List asks too (D235). They change nothing there but
// the one answer.
func PromptSources(a2p2Home string) []prompts.Source {
	p := userPlaces(a2p2Home)
	return []prompts.Source{&codexPrompts{codex: codex{p}, settle: codexSettle, stay: codexStay}, &opencodePrompts{opencode: opencode{p}}}
}

const maxAsks = 100 // open prompts of one server that are followed

var errNoAnswer = errors.New("the program did not confirm the answer")

// fit cuts a text that is too long. One that is, or in which something was
// replaced on its way here, is not shown whole.
func fit(p *prompts.Prompt) {
	if len(p.Text) > prompts.MaxText || strings.ContainsRune(p.Text+p.Folder, utf8.RuneError) {
		p.Whole = false
	}
	p.Text = p.Text[:min(len(p.Text), prompts.MaxText+1)]
}

// decode reads an object into to. known is false if the object says more than
// the fields that a2p2 understands, all of which are named.
func decode(raw json.RawMessage, to any, fields ...string) (known bool, err error) {
	if err := json.Unmarshal(raw, to); err != nil {
		return false, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return false, err
	}
	for name, value := range all {
		if string(value) != "null" && !slices.Contains(fields, name) {
			return false, nil
		}
	}
	return true, nil
}
