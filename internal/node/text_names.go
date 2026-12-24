package node

import (
	"context"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Names in the text of a message: "@bob look at this" addresses bob (D206). A
// name may stand in brackets, quotes, * or _, and in a list such as
// @bob/@carol. Words, mail addresses, URLs, paths, code, packages such as
// @types/node and lines quoted with > hold none.

var (
	textCode  = regexp.MustCompile("`[^`\n]*`")
	textQuote = regexp.MustCompile(`(?m)^[ \t]*>.*$`)
	textURL   = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://\S+`)
	textAt    = regexp.MustCompile(`@([A-Za-z0-9_][A-Za-z0-9_.-]*)(?:@([A-Za-z0-9_]+))?`)
	// nameGoes matches what shows that the word goes on, as a package or path does.
	nameGoes = regexp.MustCompile(`^(?:[A-Za-z0-9_@-]|\.[A-Za-z0-9_]|/[A-Za-z0-9_.*-])`)
)

// marks may stand around a name: emphasis and quotes.
const marks = `*_"'`

// startsName reports whether a name may start after before. It drops marks,
// then wants the start, white space or an opening bracket or quote.
func startsName(before string) bool {
	p := strings.TrimRight(before, marks)
	r, _ := utf8.DecodeLastRuneInString(p)
	return p == "" || unicode.IsSpace(r) || strings.ContainsRune("([{<“‘«„", r)
}

// textName is a name after @, with the start of its machine's ID if given.
type textName struct{ label, machine string }

func (n textName) String() string {
	if n.machine == "" {
		return "@" + n.label
	}
	return "@" + n.label + "@" + n.machine
}

// textNames lists the names in the text, each once. A text for everyone has
// none: it reaches them anyway.
func textNames(text string) []textName {
	if core.MarkedForEveryone(text) || !strings.Contains(text, "@") {
		return nil
	}
	blank := func(s string) string { return strings.Repeat("x", len(s)) }
	text = withoutFences(text)
	text = textCode.ReplaceAllStringFunc(text, blank)
	text = textQuote.ReplaceAllStringFunc(text, blank)
	text = textURL.ReplaceAllStringFunc(text, blank)
	var out []textName
	end := 0 // of the name before
	for _, m := range textAt.FindAllStringSubmatchIndex(text, -1) {
		listed := end > 0 && strings.Trim(text[end:m[0]], marks) == "/"
		if !listed && !startsName(text[:m[0]]) || nameGoes.MatchString(text[m[1]:]) {
			continue
		}
		end = m[1]
		// A name opened with _ is closed with it: _@bob_ names bob.
		closing := ""
		if strings.HasSuffix(strings.TrimRight(text[:m[0]], `*"'`), "_") {
			closing = "_"
		}
		n := textName{label: text[m[2]:m[3]]}
		if m[4] >= 0 {
			n.machine = strings.TrimRight(strings.ToLower(text[m[4]:m[5]]), closing)
		} else if n.label = strings.TrimRight(n.label, ".-"+closing); n.label == "" || strings.EqualFold(n.label, Everyone) {
			continue
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// withoutFences blanks what stands between three or more backticks and the
// next run of as many, or the end.
func withoutFences(text string) string {
	var b strings.Builder
	for {
		i := strings.Index(text, "```")
		if i < 0 {
			return b.String() + text
		}
		b.WriteString(text[:i])
		rest := strings.TrimLeft(text[i:], "`")
		fence := text[i : len(text)-len(rest)]
		b.WriteString("x")
		_, after, closed := strings.Cut(rest, fence)
		if !closed {
			return b.String()
		}
		text = strings.TrimLeft(after, "`")
	}
}

// addText adds to d the agents that its text names, and says in sent which they
// are and which names nobody has. A name that several agents have is refused.
func (s *Surface) addText(ctx context.Context, d *Draft, sent *Sent) error {
	names := textNames(d.Text)
	if len(names) == 0 || d.Everyone {
		return nil
	}
	st, err := s.r.State(d.Room)
	if err != nil {
		return err
	}
	var writers []store.Writer
	if err := s.m.st.View(ctx, func(rd *store.Reader) (err error) {
		writers, err = rd.Writers(d.Room, st.Members, math.MaxInt)
		return err
	}); err != nil {
		return err
	}
	local, err := s.m.st.Agents(ctx)
	if err != nil {
		return err
	}
	known := []core.Addressee{{Node: s.m.ID, Agent: HumanLabel}}
	for _, a := range local {
		known = append(known, core.Addressee{Node: s.m.ID, Agent: a.Label})
	}
	for _, w := range writers {
		known = append(known, core.Addressee{Node: w.Node, Agent: w.Agent})
	}
	self := core.Addressee{Node: s.m.ID, Agent: d.Agent}
	for _, n := range names {
		fits := func(a core.Addressee) bool {
			return strings.EqualFold(a.Agent, n.label) &&
				(n.machine == "" || len(n.machine) >= MinMachinePrefix && strings.HasPrefix(a.Node, n.machine))
		}
		if fits(self) || slices.ContainsFunc(d.To, fits) {
			continue
		}
		var same []core.Addressee
		for _, a := range known {
			if fits(a) && !slices.Contains(same, a) {
				same = append(same, a)
			}
		}
		switch {
		case n.machine == "" && IsPerson(n.label):
			same = known[:1]
		case n.machine != "" && len(same) == 0:
			// An agent not heard from here is taken as --to takes it.
			if same, err = s.addresseesWith(ctx, d.Room, []string{n.label + "@" + n.machine}, sendRoute{}); err != nil {
				return err
			}
		}
		switch {
		case len(same) == 1:
			d.To = append(d.To, same[0])
			sent.NotTold = slices.DeleteFunc(sent.NotTold, func(a core.Addressee) bool { return a == same[0] })
			sent.FromText = append(sent.FromText, same[0])
		case len(same) > 1:
			return userErr("%s could be %s: write one of them in full, or put the name in backticks if you address nobody; nothing was sent",
				n, strings.Join(s.AgentIDs(ctx, same), " or "))
		case !startsWithDigit(n.label):
			sent.Unknown = append(sent.Unknown, n.String())
		}
	}
	if len(d.To) > core.MaxTo {
		return tooManyTo()
	}
	return nil
}

func startsWithDigit(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return '0' <= r && r <= '9'
}
