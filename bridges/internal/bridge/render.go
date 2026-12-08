package bridge

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/slack-go/slack"
)

// Slack Block Kit limits (B18).
const (
	maxSection   = 3000 // characters of a section's text
	maxBlocks    = 50
	maxButton    = 75 // characters of a button's text
	maxButtons   = 25 // elements of one actions block
	maxNameRunes = 64 // B16
)

// escape shows every control, format (bidi, invisible), separator and
// private-use character as \u{x}, as a2p2's display escaping does (B16),
// so text cannot hide or reorder what is around it. With lines, a newline
// and a tab stay. It is stricter than a2p2's EscapeDisplayText: a joiner
// inside an emoji sequence is shown escaped too.
func escape(s string, lines bool) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case lines && (r == '\n' || r == '\t'):
			b.WriteRune(r)
		case r == utf8.RuneError, unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Co):
			fmt.Fprintf(&b, `\u{%x}`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// name is a name or label as shown: escaped, one line, at most 64 runes.
func name(s string) string { return cut(escape(s, false), maxNameRunes) }

// cut shortens s to n runes, marking the cut with an ellipsis.
func cut(s string, n int) string {
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n-1]) + "…"
}

// split cuts s into pieces of at most n runes, at a line break or a space
// where one is near the end.
func split(s string, n int) []string {
	var out []string
	rs := []rune(s)
	for len(rs) > n {
		at := n
		for i := n - 1; i > n*3/4; i-- {
			if rs[i] == '\n' || rs[i] == ' ' {
				at = i + 1
				break
			}
		}
		out = append(out, string(rs[:at]))
		rs = rs[at:]
	}
	if len(rs) > 0 || len(out) == 0 {
		out = append(out, string(rs))
	}
	return out
}

// plain is a plain_text object: Slack shows it as written, with no
// mentions, links or formatting, so a2p2 text cannot ping anyone (B17).
func plain(s string) *slack.TextBlockObject {
	return slack.NewTextBlockObject(slack.PlainTextType, s, false, false)
}

// inviteToken matches an a2p2 invite token, which the bridge never relays
// (B10). Short codes are not matched.
var inviteToken = regexp.MustCompile(`(?i)a2p2:[A-Za-z0-9_+/=-]{16,}`)

func hasInvite(s string) bool { return inviteToken.MatchString(s) }

// The hint every question post carries (B20).
const replyHint = "Tap a choice, or reply in this thread to answer in words. If a button fails, reply in this thread."

// buttonValue carries the question's id, version, choice index and nonce
// (B13), checked against the state when a tap arrives.
func buttonValue(id, version string, i int, nonce string) string {
	return strings.Join([]string{"v1", id, version, strconv.Itoa(i), nonce}, "|")
}

type tap struct {
	ID, Version, Nonce string
	Index              int
}

func parseButton(v string) (tap, bool) {
	p := strings.Split(v, "|")
	if len(p) != 5 || p[0] != "v1" {
		return tap{}, false
	}
	i, err := strconv.Atoi(p[3])
	if err != nil || i < 0 {
		return tap{}, false
	}
	return tap{ID: p[1], Version: p[2], Index: i, Nonce: p[4]}, true
}

// questionBlocks is a question post: who asks, the text, the choices as
// buttons, and the hint. footer, when set, replaces the buttons and hint
// (a closed or answered question).
func questionBlocks(asker, text string, choices []string, id, version, nonce, footer string) []slack.Block {
	blocks := []slack.Block{slack.NewContextBlock("", plain(name(asker)+" asks:"))}
	room := maxBlocks - 4 // context, choices, actions, hint
	var lines []string
	var buttons []slack.BlockElement
	for i, c := range choices {
		c = escape(c, false)
		label := c
		if utf8.RuneCountInString(label) > maxButton || len(choices) > maxButtons {
			// Too long for a button: a numbered line, and a short button.
			lines = append(lines, fmt.Sprintf("%d. %s", i+1, c))
			label = strconv.Itoa(i + 1)
		}
		if i < maxButtons {
			b := slack.NewButtonBlockElement(fmt.Sprintf("a2p2_choice_%d", i), buttonValue(id, version, i, nonce), plain(label))
			buttons = append(buttons, b)
		}
	}
	parts := split(escape(text, true), maxSection)
	if len(parts) > room {
		parts = append(parts[:room-1], "(cut: the rest is at the terminal, in a2p2 ui)")
	}
	for _, p := range parts {
		blocks = append(blocks, slack.NewSectionBlock(plain(p), nil, nil))
	}
	if len(lines) > 0 {
		blocks = append(blocks, slack.NewSectionBlock(plain(cut(strings.Join(lines, "\n"), maxSection)), nil, nil))
	}
	if footer != "" {
		return append(blocks, slack.NewContextBlock("", plain(footer)))
	}
	if len(buttons) > 0 {
		blocks = append(blocks, slack.NewActionBlock("a2p2_choices", buttons...))
	}
	return append(blocks, slack.NewContextBlock("", plain(replyHint)))
}

// noticeBlocks is a content-free notice: one line, no a2p2 text.
func noticeBlocks(line string) []slack.Block {
	return []slack.Block{slack.NewSectionBlock(plain(line), nil, nil)}
}
