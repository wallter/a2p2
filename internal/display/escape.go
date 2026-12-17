package display

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var hiddenRanges = [][2]rune{
	{0x0000, 0x001f},
	{0x007f, 0x009f},
	{0x00ad, 0x00ad},
	{0x034f, 0x034f},
	{0x0600, 0x0605},
	{0x061c, 0x061c},
	{0x06dd, 0x06dd},
	{0x070f, 0x070f},
	{0x0890, 0x0891},
	{0x08e2, 0x08e2},
	{0x115f, 0x1160},
	{0x17b4, 0x17b5},
	{0x180b, 0x180f},
	{0x200b, 0x200f},
	{0x2028, 0x202e},
	{0x2060, 0x206f},
	{0x3164, 0x3164},
	{0xd800, 0xdfff},
	{0xfe00, 0xfe0f},
	{0xfeff, 0xfeff},
	{0xffa0, 0xffa0},
	{0xfff0, 0xfffb},
	{0x110bd, 0x110bd},
	{0x110cd, 0x110cd},
	{0x13430, 0x1343f},
	{0x1bca0, 0x1bca3},
	{0x1d173, 0x1d17a},
	{0xe0000, 0xe0fff},
}

var emojiRanges = [][2]rune{
	{0x00a9, 0x00a9}, {0x00ae, 0x00ae}, {0x203c, 0x203c}, {0x2049, 0x2049},
	{0x2122, 0x2122}, {0x2139, 0x2139}, {0x2194, 0x21aa}, {0x231a, 0x23ff},
	{0x24c2, 0x24c2}, {0x25aa, 0x27bf}, {0x2934, 0x2935}, {0x2b05, 0x2b55},
	{0x3030, 0x3030}, {0x303d, 0x303d}, {0x3297, 0x3297}, {0x3299, 0x3299},
	{0x1f000, 0x1faff},
}

var joiningRanges = [][2]rune{
	{0x0600, 0x08ff}, {0x0900, 0x0dff}, {0x1000, 0x109f}, {0x1780, 0x18af},
	{0xfb50, 0xfdff}, {0xfe70, 0xfefe},
}

var rtlRanges = [][2]rune{
	{0x0590, 0x08ff}, {0xfb1d, 0xfdff}, {0xfe70, 0xfefe}, {0x10800, 0x10fff}, {0x1e800, 0x1efff},
}

var rtlLetterRanges = [][2]rune{
	{0x05d0, 0x05ea}, {0x05ef, 0x05f2}, {0x0620, 0x064a}, {0x066e, 0x066f}, {0x0671, 0x06d3},
	{0x06d5, 0x06d5}, {0x06ee, 0x06ef}, {0x06fa, 0x06fc}, {0x06ff, 0x06ff}, {0x0710, 0x0710},
	{0x0712, 0x072f}, {0x074d, 0x07a5}, {0x07b1, 0x07b1}, {0x07ca, 0x07ea}, {0x0800, 0x0815},
	{0x0840, 0x0858}, {0x0860, 0x086a}, {0x0870, 0x0887}, {0x0889, 0x088e}, {0x08a0, 0x08c9},
	{0xfb1d, 0xfb1d}, {0xfb1f, 0xfb28}, {0xfb2a, 0xfb36}, {0xfb38, 0xfb3c}, {0xfb3e, 0xfb3e},
	{0xfb40, 0xfb41}, {0xfb43, 0xfb44}, {0xfb46, 0xfbb1}, {0xfbd3, 0xfd3d}, {0xfd50, 0xfd8f},
	{0xfd92, 0xfdc7}, {0xfdf0, 0xfdfb}, {0xfe70, 0xfe74}, {0xfe76, 0xfefc},
}

var spacelessRanges = [][2]rune{
	{0x0e00, 0x0fff}, {0x1000, 0x109f}, {0x1780, 0x17ff},
}

var hanRanges = [][2]rune{
	{0x3400, 0x4dbf}, {0x4e00, 0x9fff}, {0xf900, 0xfaff}, {0x20000, 0x3ffff},
}

var flagTags = []string{tagged("gbeng"), tagged("gbsct"), tagged("gbwls")}

func tagged(s string) string {
	var b strings.Builder
	for _, r := range s {
		b.WriteRune(0xe0000 + r)
	}
	b.WriteRune(0xe007f)
	return b.String()
}

func EmojiRanges() [][2]rune     { return slices.Clone(emojiRanges) }
func JoiningRanges() [][2]rune   { return slices.Clone(joiningRanges) }
func RTLLetterRanges() [][2]rune { return slices.Clone(rtlLetterRanges) }
func SpacelessRanges() [][2]rune { return slices.Clone(spacelessRanges) }
func HanRanges() [][2]rune       { return slices.Clone(hanRanges) }

func HiddenRanges() [][2]rune { return slices.Clone(hiddenRanges) }

func Hidden(r rune) bool { return inRanges(hiddenRanges, r) }

func inRanges(tab [][2]rune, r rune) bool {
	_, found := slices.BinarySearchFunc(tab, r, func(rg [2]rune, r rune) int {
		switch {
		case rg[1] < r:
			return -1
		case rg[0] > r:
			return 1
		}
		return 0
	})
	return found
}

func EscapeDisplay(s string) string { return escapeText(s, false) }

func EscapeDisplayLines(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = EscapeDisplay(l)
	}
	return strings.Join(lines, "\n")
}

func EscapeDisplayText(text string) string { return escapeText(text, true) }

func EscapeChoice(s string) string {
	t := escapeText(s, false)
	if !strings.ContainsFunc(t, blankChoice) && !strings.HasPrefix(t, " ") && !strings.HasSuffix(t, " ") && !strings.Contains(t, "  ") {
		return t
	}
	rs := []rune(t)
	var b strings.Builder
	for i, r := range rs {
		switch {
		case blankChoice(r):
			fmt.Fprintf(&b, `\u{%x}`, r)
		case r == ' ' && (i == 0 || i == len(rs)-1 || rs[i-1] == ' ' || rs[i+1] == ' '):
			b.WriteString(`\u{20}`)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func ChoiceHidden(s string) bool { return EscapeChoice(s) != s }

func blankChoice(r rune) bool { return r != ' ' && unicode.Is(unicode.Zs, r) || r == 0x2800 }

func DisplayHidden(s string) bool { return EscapeDisplay(s) != s }

func Isolate(s string) string { return string(isoOpen) + s + string(isoClose) }

const (
	isoOpen  = '\u2068'
	isoClose = '\u2069'
)

type Part struct {
	Text     string
	Isolated bool
}

func Isolated(text string) []Part {
	var out []Part
	for text != "" {
		before, rest, found := strings.Cut(text, string(isoOpen))
		if before != "" {
			out = append(out, Part{Text: before})
		}
		if !found {
			break
		}
		inner, after, _ := strings.Cut(rest, string(isoClose))
		out = append(out, Part{Text: inner, Isolated: true})
		text = after
	}
	return out
}

func RightToLeft(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return inRanges(rtlRanges, r) })
}

const (
	clsEmoji = 1 << iota
	clsSelector
	clsJoining
	clsKeycap
	clsRTL
	clsSpaceless
	clsHan
)

func escapeText(text string, lines bool) string {
	if !needsEscape(text, lines) {
		return text
	}
	var b strings.Builder
	prev := 0
	for i := 0; i < len(text); {
		r, n := utf8.DecodeRuneInString(text[i:])
		rest := text[i+n:]
		if tail := flagTail(r, rest); tail != "" {
			b.WriteString(text[i : i+n+len(tail)])
			prev = clsEmoji
			i += n + len(tail)
			continue
		}
		if lines && r == '\r' && strings.HasPrefix(rest, "\n") {
			b.WriteByte('\n')
			prev = 0
			i += n + 1
			continue
		}
		hide := Hidden(r)
		next := 0
		nr, _ := utf8.DecodeRuneInString(rest)
		nc := textClass(nr)
		switch {
		case r == utf8.RuneError && n == 1:
		case r == '\n' || r == '\t':
			hide = !lines
		case r == '\\' && literalEscape(rest):
			hide = true
		case r == 0x200d && prev&(clsEmoji|clsSelector) != 0 && nc&clsEmoji != 0,
			(r == 0x200c || r == 0x200d) && prev&clsJoining != 0 && nc&clsJoining != 0,
			(r == 0x200f || r == 0x061c) && prev&clsRTL != 0 && nc&clsRTL != 0,
			r == 0x200b && prev&clsSpaceless != 0 && nc&clsSpaceless != 0,
			r >= 0xe0100 && r <= 0xe01ef && prev&clsHan != 0:
			hide = false
		case (r == 0xfe0e || r == 0xfe0f) && prev&clsEmoji != 0:
			hide, next = false, clsSelector
		case (r == 0xfe0e || r == 0xfe0f) && prev&clsKeycap != 0:
			hide = false
		case !hide:
			next = textClass(r)
		}
		writeRune(&b, text[i:i+n], r, n, hide)
		prev = next
		i += n
	}
	return b.String()
}

func literalEscape(rest string) bool {
	return strings.HasPrefix(rest, "u{") || strings.HasPrefix(rest, "x{")
}

func flagTail(r rune, rest string) string {
	if r != 0x1f3f4 {
		return ""
	}
	for _, t := range flagTags {
		if strings.HasPrefix(rest, t) {
			return t
		}
	}
	return ""
}

func textClass(r rune) int {
	if Hidden(r) {
		return 0
	}
	c := 0
	if r >= '0' && r <= '9' || r == '#' || r == '*' {
		c |= clsKeycap
	}
	if inRanges(emojiRanges, r) {
		c |= clsEmoji
	}
	if inRanges(joiningRanges, r) {
		c |= clsJoining
	}
	if inRanges(rtlLetterRanges, r) {
		c |= clsRTL
	}
	if inRanges(spacelessRanges, r) {
		c |= clsSpaceless
	}
	if inRanges(hanRanges, r) {
		c |= clsHan
	}
	return c
}

func needsEscape(s string, lines bool) bool {
	for i, r := range s {
		if r >= ' ' && r <= '~' {
			if r == '\\' && literalEscape(s[i+1:]) {
				return true
			}
			continue
		}
		if lines && (r == '\n' || r == '\t') {
			continue
		}
		if r == utf8.RuneError || Hidden(r) {
			return true
		}
	}
	return false
}

func writeRune(b *strings.Builder, raw string, r rune, n int, hide bool) {
	switch {
	case r == utf8.RuneError && n == 1:
		fmt.Fprintf(b, `\x{%02x}`, raw[0])
	case hide:
		fmt.Fprintf(b, `\u{%x}`, r)
	default:
		b.WriteString(raw)
	}
}

func LabelKey(l string) string {
	var b strings.Builder
	blank := false
	for _, r := range EscapeDisplay(l) {
		switch {
		case keptUnseen(r):
		case labelBlank(r):
			blank = true
		default:
			if blank && b.Len() > 0 {
				b.WriteByte(' ')
			}
			blank = false
			b.WriteRune(r)
		}
	}
	return strings.ToLower(b.String())
}

func keptUnseen(r rune) bool {
	switch r {
	case 0x200b, 0x200c, 0x200d, 0x200f, 0x061c, 0xfe0e, 0xfe0f:
		return true
	}
	return r >= 0xe0100 && r <= 0xe01ef
}

func labelBlank(r rune) bool { return unicode.Is(unicode.White_Space, r) || r == 0x2800 }
