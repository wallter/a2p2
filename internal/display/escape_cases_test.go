package display

import (
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestRightToLeftLettersAreLettersOfRightToLeftScripts(t *testing.T) {
	prev := rune(-1)
	for _, rg := range rtlLetterRanges {
		if rg[0] > rg[1] || rg[0] <= prev {
			t.Errorf("range %x-%x is out of order or overlaps", rg[0], rg[1])
		}
		prev = rg[1]
		for r := rg[0]; r <= rg[1]; r++ {
			if !unicode.IsLetter(r) || !inRanges(rtlRanges, r) || Hidden(r) {
				t.Errorf("U+%04X is not a right-to-left letter", r)
			}
		}
	}
}

func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '\\' && i+2 < len(s) && (s[i+1] == 'u' || s[i+1] == 'x') && s[i+2] == '{' {
			if end := strings.IndexByte(s[i:], '}'); end > 3 {
				if v, err := strconv.ParseUint(s[i+3:i+end], 16, 32); err == nil {
					if s[i+1] == 'u' {
						b.WriteRune(rune(v))
					} else {
						b.WriteByte(byte(v))
					}
					i += end + 1
					continue
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func keptInvisible(r rune) bool {
	switch {
	case r == 0x200b, r == 0x200c, r == 0x200d, r == 0x200f, r == 0x061c, r == 0xfe0e, r == 0xfe0f,
		r >= 0xe0100 && r <= 0xe01ef, r >= 0xe0061 && r <= 0xe007a, r == 0xe007f:
		return true
	}
	return false
}

func FuzzEscapeDisplay(f *testing.F) {
	seeds := []string{"", "ok", "\x1b[2K\u202e\n", "👨\u200d💻\ufe0f\ufe0f", "\xff\xed\xa0\x80", "a\U000E0041\u200d",
		"\\u{202e}", "\\\\u{", "a\r\nb", "🏴" + tagged("gbeng"), "葛\U000E0100", "של\u200fום"}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		one := EscapeDisplay(s)
		if !utf8.ValidString(one) || strings.ContainsAny(one, "\n\t\r") {
			t.Fatalf("EscapeDisplay(%q) = %q", s, one)
		}
		for _, r := range one {
			if Hidden(r) && !keptInvisible(r) {
				t.Fatalf("EscapeDisplay(%q) kept U+%04X", s, r)
			}
		}
		if unescape(one) != s {
			t.Fatalf("EscapeDisplay(%q) = %q reads back as %q", s, one, unescape(one))
		}
		if DisplayHidden(s) != (one != s) {
			t.Fatalf("DisplayHidden(%q)", s)
		}
		if lines := EscapeDisplayLines(s); strings.Count(lines, "\n") != strings.Count(s, "\n") {
			t.Fatalf("EscapeDisplayLines(%q) = %q", s, lines)
		}
		if c := EscapeChoice(s); !utf8.ValidString(c) || strings.ContainsAny(c, "\n\t") {
			t.Fatalf("EscapeChoice(%q) = %q", s, c)
		}
		text := EscapeDisplayText(s)
		if !utf8.ValidString(text) {
			t.Fatalf("EscapeDisplayText(%q) is not UTF-8", s)
		}
		for _, r := range text {
			if Hidden(r) && r != '\n' && r != '\t' && !keptInvisible(r) {
				t.Fatalf("EscapeDisplayText(%q) kept U+%04X", s, r)
			}
		}
		if unescape(text) != strings.ReplaceAll(s, "\r\n", "\n") {
			t.Fatalf("EscapeDisplayText(%q) = %q reads back as %q", s, text, unescape(text))
		}
	})
}

type escapeCase struct {
	Name   string  `json:"name"`
	In     string  `json:"in"`
	Line   *string `json:"line"`
	Text   *string `json:"text"`
	Choice *string `json:"choice"`
	Label  *string `json:"label"`
}

func escapeCases(t *testing.T) []escapeCase {
	t.Helper()
	b, err := os.ReadFile("testdata/escape_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cs []escapeCase
	if err := json.Unmarshal(b, &cs); err != nil {
		t.Fatal(err)
	}
	return cs
}

func TestEscapeCasesShowHonestTextAsWrittenAndEveryEscapeApart(t *testing.T) {
	cs := escapeCases(t)
	if len(cs) < 30 {
		t.Fatalf("%d cases", len(cs))
	}
	for _, c := range cs {
		for _, x := range []struct {
			fn   string
			want *string
			got  string
		}{{"EscapeDisplay", c.Line, EscapeDisplay(c.In)}, {"EscapeDisplayText", c.Text, EscapeDisplayText(c.In)},
			{"EscapeChoice", c.Choice, EscapeChoice(c.In)}} {
			if x.want != nil && x.got != *x.want {
				t.Errorf("%s: %s(%q) = %q, want %q", c.Name, x.fn, c.In, x.got, *x.want)
			}
		}
	}
}

func TestLabelKeyCountsEveryUnicodeSpaceAsASpace(t *testing.T) {
	n := 0
	for _, c := range escapeCases(t) {
		if c.Label == nil {
			continue
		}
		n++
		if got := LabelKey(c.In); got != *c.Label {
			t.Errorf("%s: LabelKey(%q) = %q, want %q", c.Name, c.In, got, *c.Label)
		}
	}
	if n < 10 {
		t.Fatalf("%d label cases", n)
	}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if unicode.Is(unicode.White_Space, r) && !Hidden(r) && LabelKey("a"+string(r)+"b") != "a b" {
			t.Errorf("U+%04X is not a space in a label: %q", r, LabelKey("a"+string(r)+"b"))
		}
	}
}

func TestALiteralEscapeIsNotShownAsTheCharacterItNames(t *testing.T) {
	real, typed := EscapeDisplay("ops\u202e"), EscapeDisplay(EscapeDisplay("ops\u202e"))
	if real == typed {
		t.Fatalf("both shown as %q", real)
	}
	if unescape(typed) != EscapeDisplay("ops\u202e") {
		t.Fatalf("%q does not read back as the text typed", typed)
	}
}

func TestIsolatedFindsThePiecesIsolateWrote(t *testing.T) {
	text := "add machine 0123 (" + Isolate("bob") + ") to room " + Isolate("שלום, team") + " (r_1)"
	got := Isolated(text)
	want := []Part{{"add machine 0123 (", false}, {"bob", true}, {") to room ", false}, {"שלום, team", true}, {" (r_1)", false}}
	if !slices.Equal(got, want) {
		t.Fatalf("Isolated(%q) = %+v", text, got)
	}
	if RightToLeft("bob") || !RightToLeft("שלום, team") || !RightToLeft("عربي") {
		t.Error("RightToLeft")
	}
	if got := Isolated("a" + string(isoOpen) + "b"); !slices.Equal(got, []Part{{"a", false}, {"b", true}}) {
		t.Errorf("an open isolate: %+v", got)
	}

	if e := EscapeDisplay("x" + string(isoOpen) + "y" + string(isoClose) + "z"); strings.ContainsAny(e, string(isoOpen)+string(isoClose)) {
		t.Errorf("EscapeDisplay kept an isolate: %q", e)
	}
}
