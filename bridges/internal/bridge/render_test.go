package bridge

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

// B18: long text is split under Slack's limits, and a message never has
// more than 50 blocks or a button longer than 75 characters.
func TestBlocksStayWithinSlackLimits(t *testing.T) {
	text := strings.Repeat("word ", 40000) // 200,000 characters
	var choices []string
	for i := 0; i < 30; i++ {
		choices = append(choices, strings.Repeat("c", 100))
	}
	bs := questionBlocks(strings.Repeat("n", 200), text, choices, "id", "v", "nonce", "")
	if len(bs) > maxBlocks {
		t.Fatalf("%d blocks", len(bs))
	}
	b, _ := json.Marshal(bs)
	var raw []map[string]any
	json.Unmarshal(b, &raw)
	for _, blk := range raw {
		if txt, ok := blk["text"].(map[string]any); ok {
			if n := utf8.RuneCountInString(txt["text"].(string)); n > maxSection {
				t.Errorf("section of %d characters", n)
			}
		}
		if els, ok := blk["elements"].([]any); ok && blk["type"] == "actions" {
			if len(els) > maxButtons {
				t.Errorf("%d buttons", len(els))
			}
			for _, e := range els {
				label := e.(map[string]any)["text"].(map[string]any)["text"].(string)
				if utf8.RuneCountInString(label) > maxButton {
					t.Errorf("button of %d characters", utf8.RuneCountInString(label))
				}
			}
		}
	}
	if name(strings.Repeat("x", 100)) != strings.Repeat("x", 63)+"…" {
		t.Error("names are not cut to 64 characters")
	}
}

func TestEscapeShowsHiddenCharacters(t *testing.T) {
	for in, want := range map[string]string{
		"a\u202eb":      `a\u{202e}b`,
		"a\u200bb":      `a\u{200b}b`,
		"a\x1b[31mb":    `a\u{1b}[31mb`,
		"line\nnext":    "line\nnext",
		"tab\there":     "tab\there",
		"tag\U000E0041": `tag\u{e0041}`,
	} {
		if got := escape(in, true); got != want {
			t.Errorf("escape(%q) = %q, want %q", in, got, want)
		}
	}
	if got := escape("a\nb", false); got != `a\u{a}b` {
		t.Errorf("one-line escape kept a newline: %q", got)
	}
	if !hasInvite("join with a2p2:AAAAAAAAAAAAAAAAAAAAAAAA") || hasInvite("ticket ABC-123") {
		t.Error("invite token match")
	}
}
