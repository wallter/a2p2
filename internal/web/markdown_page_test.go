package web

import (
	"bufio"
	"encoding/json"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

// Message text on the page is drawn as markdown by static/markdown.js: a
// display aid for text that comes from other machines, so it can neither
// hide nor fake anything. The script runs in node as it is
// (testdata/page_harness.js, markdownScenario).

type mdNode struct {
	T     string   `json:"t"`
	Tag   string   `json:"tag"`
	Cls   string   `json:"cls"`
	Role  string   `json:"role"`
	Level string   `json:"level"`
	Value string   `json:"value"`
	Attrs []string `json:"attrs"`
	Kids  []mdNode `json:"kids"`
}

func (n mdNode) text() string {
	if n.Tag == "" {
		return n.T
	}
	s := ""
	for _, k := range n.Kids {
		s += k.text()
	}
	return s
}

// find returns the nodes of tag, depth first.
func (n mdNode) find(tag string) []mdNode {
	var out []mdNode
	if n.Tag == tag {
		out = append(out, n)
	}
	for _, k := range n.Kids {
		out = append(out, k.find(tag)...)
	}
	return out
}

func mdAll(ns []mdNode) mdNode { return mdNode{Tag: "root", Kids: ns} }

type mdPageState struct {
	Tags []string `json:"tags"`
	Text string   `json:"text"`
	Link string   `json:"link"`
	Cls  string   `json:"cls"`
}

type mdResult struct {
	Errors []string `json:"errors"`
	MD     struct {
		Trees   [][]mdNode `json:"trees"`
		Escaped []string   `json:"escaped"`
		Hostile []struct {
			MS, Count, Depth, Len int
		} `json:"hostile"`
		RendersOnRedraw int `json:"rendersOnRedraw"`
	} `json:"md"`
	Page struct {
		Stream      mdPageState `json:"stream"`
		Written     mdPageState `json:"written"`
		WrittenKept mdPageState `json:"writtenKept"`
		Formatted   mdPageState `json:"formatted"`
		Question    mdPageState `json:"question"`
		Request     mdPageState `json:"request"`
		Choices     []string    `json:"choices"`
		ThreadTags  []string    `json:"threadTags"`

		Thread                mdPageState `json:"thread"`
		ThreadAfter           mdPageState `json:"threadAfter"`
		StreamAfterThread     mdPageState `json:"streamAfterThread"`
		CardAfterStreamToggle mdPageState `json:"cardAfterStreamToggle"`
		CardWritten           mdPageState `json:"cardWritten"`
	} `json:"mdPage"`
}

func mdRun(t *testing.T, e *env, inputs, hostile []string, thread string) mdResult {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("not run on Windows: the harness has not been tried there")
	}
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("A2P2_REQUIRE_NODE") != "" {
			t.Fatal("A2P2_REQUIRE_NODE is set and node is not on PATH")
		}
		t.Skip("node is not on PATH: the page script was not run (make web-js reports this too)")
	}
	room := ""
	for _, r := range e.state(t).Status.Rooms {
		if r.Label == "team" {
			room = r.ID
		}
	}
	if inputs == nil {
		inputs = []string{}
	}
	if hostile == nil {
		hostile = []string{}
	}
	b, _ := json.Marshal(map[string]any{"md": map[string]any{"inputs": inputs, "hostile": hostile, "thread": thread}})
	specFile := filepath.Join(t.TempDir(), "spec.json")
	if err := os.WriteFile(specFile, b, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nodeBin, "testdata/page_harness.js", "static/index.html", "static/app.js", e.srv.URL, "c="+e.ss.Code(), room)
	cmd.Env = append(os.Environ(), "NEEDS_SPEC_FILE="+specFile)
	outp, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	rd := bufio.NewReaderSize(outp, 1<<24)
	var last string
	for {
		line, err := rd.ReadString('\n')
		if strings.TrimSpace(line) != "" {
			last = line
		}
		if err != nil {
			break
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("node: %v", err)
	}
	var got mdResult
	if err := json.Unmarshal([]byte(last), &got); err != nil {
		t.Fatalf("harness output %.300q: %v", last, err)
	}
	if len(got.Errors) > 0 {
		t.Errorf("errors: %v", got.Errors)
	}
	return got
}

func mdSetup(t *testing.T) (*env, string) {
	t.Helper()
	e, alice := setupFiles(t)
	p := t.TempDir() + "/log.txt"
	if err := os.WriteFile(p, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.AskBeforeFiles(e.ctx, "team", true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.SendFiles(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: "**not bold** `code` # not a heading"}, []string{p}); err != nil {
		t.Fatal(err)
	}
	m, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: "# Heading\n\n**bold** text <b>x</b> [a](http://e.example/x)"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: "## Ask\n- one\n- two", To: []string{e.s.HumanID()},
		Choices: []string{"**yes**"}}); err != nil {
		t.Fatal(err)
	}
	return e, m.ID
}

func TestMarkdownDrawsTheSubsetAsElementsAndNothingElse(t *testing.T) {
	e, thread := mdSetup(t)
	got := mdRun(t, e, []string{
		"# One\n###### Six\n####### seven",
		"a\nb\n\nc",
		"- a\n  - b\n  - c\n- d\n\n1. x\n2. y",
		"> quoted\n> more\n>> deeper",
		"```\n**not bold**\n<b>\n```\n`in line` and **bold** and *it*",
		"---",
		"| a | b |\n|---|:-:|\n| 1 | **2** |",
		"<img src=x onerror=alert(1)> <script>x</script> <a href=\"http://x\">y</a>",
		"[click](https://example.com/p?q=1) and [bad](a b) and [open](",
		"**unclosed *also `and [x](",
		"```\nnever closed",
		"a \u202e b \x1b[2K c",
	}, nil, thread)
	tr := got.MD.Trees
	// Headings: divs with role heading, below the page's own, never an h1 to h6.
	h := mdAll(tr[0])
	hs := []mdNode{}
	for _, n := range tr[0] {
		if n.Role == "heading" {
			hs = append(hs, n)
		}
	}
	if len(hs) != 2 || hs[0].Tag != "div" || hs[0].Level != "4" || hs[1].Level != "6" || hs[0].text() != "One" {
		t.Errorf("headings: %+v", hs)
	}
	if len(tr[0]) != 3 || tr[0][2].text() != "####### seven" {
		t.Errorf("seven # is not a heading and shows as typed: %+v", tr[0])
	}
	for _, tag := range []string{"h1", "h2", "h3", "h4", "h5", "h6"} {
		if len(h.find(tag)) != 0 {
			t.Errorf("a %s element was built", tag)
		}
	}
	if len(tr[1]) != 2 || tr[1][0].text() != "a\nb" || tr[1][1].text() != "c" {
		t.Errorf("paragraphs: line breaks kept inside, a blank line between: %+v", tr[1])
	}
	l := mdAll(tr[2])
	if len(l.find("ul")) != 2 || len(l.find("ol")) != 1 || len(l.find("li")) != 6 {
		t.Errorf("lists with one level of nesting: ul %d ol %d li %d", len(l.find("ul")), len(l.find("ol")), len(l.find("li")))
	}
	q := mdAll(tr[3]).find("blockquote")
	if len(q) != 2 {
		t.Errorf("a quote and the quote inside it: %d", len(q))
	}
	c := mdAll(tr[4])
	if pre := c.find("pre"); len(pre) != 1 || pre[0].text() != "**not bold**\n<b>" || len(pre[0].find("strong")) != 0 {
		t.Errorf("fenced code is shown as written: %+v", pre)
	}
	if len(c.find("strong")) != 1 || len(c.find("em")) != 1 || len(c.find("code")) != 2 {
		t.Errorf("inline marks: strong %d em %d code %d", len(c.find("strong")), len(c.find("em")), len(c.find("code")))
	}
	if len(mdAll(tr[5]).find("hr")) != 1 {
		t.Errorf("a rule: %+v", tr[5])
	}
	tb := mdAll(tr[6])
	if len(tb.find("table")) != 1 || len(tb.find("th")) != 2 || len(tb.find("td")) != 2 || len(tb.find("strong")) != 1 {
		t.Errorf("a pipe table: %+v", tr[6])
	}
	// HTML is text: no element of it, the characters all there.
	html := mdAll(tr[7])
	for _, tag := range []string{"img", "script", "a"} {
		if len(html.find(tag)) != 0 {
			t.Errorf("a %s element was built from the message's HTML", tag)
		}
	}
	if !strings.Contains(html.text(), "<img src=x onerror=alert(1)>") || !strings.Contains(html.text(), `<a href="http://x">y</a>`) {
		t.Errorf("HTML does not show as typed: %q", html.text())
	}
	// A link is its label and the whole url as text, nothing to click.
	ln := mdAll(tr[8])
	if len(ln.find("a")) != 0 || !strings.Contains(ln.text(), "click [https://example.com/p?q=1] and [bad](a b) and [open](") {
		t.Errorf("links: %q", ln.text())
	}
	if mdAll(tr[9]).text() != "**unclosed *also `and [x](" || mdAll(tr[10]).text() != "```\nnever closed" {
		t.Errorf("malformed or unclosed shows as typed: %q, %q", mdAll(tr[9]).text(), mdAll(tr[10]).text())
	}
	// The escape rules ran first: what is hidden stays written out.
	if got := mdAll(tr[11]).text(); strings.ContainsAny(got, "\u202e\x1b") || !strings.Contains(got, `\u{202e}`) {
		t.Errorf("hidden characters are not written out: %q", got)
	}
	// No element of any kind carries an attribute that loads or links.
	var attrs func(ns []mdNode) []string
	attrs = func(ns []mdNode) []string {
		var out []string
		for _, n := range ns {
			for _, a := range n.Attrs {
				if a != "role" && a != "aria-level" && a != "value" {
					out = append(out, a)
				}
			}
			out = append(out, attrs(n.Kids)...)
		}
		return out
	}
	for _, ts := range tr {
		if a := attrs(ts); len(a) != 0 {
			t.Errorf("attributes besides role, aria-level and value: %v", a)
		}
	}
}

// A person may answer "3": each item keeps the number it was typed with,
// a list that changes kind starts another, and a number the browser would
// write differently is not made an item.
func TestMarkdownListsKeepTheNumbersAsTyped(t *testing.T) {
	e, thread := mdSetup(t)
	tr := mdRun(t, e, []string{"3. delete it\n1. keep it\n- other\n  7. nested\n  - dash", "007. bond\n99999999999. large"}, nil, thread).MD.Trees
	var got []string
	for _, l := range mdAll(tr[0]).find("li") {
		got = append(got, l.Value)
	}
	if s := strings.Join(got, ","); s != "3,1,,7," {
		t.Errorf("numbers %q", s)
	}
	if l := mdAll(tr[0]); len(l.find("ol")) != 2 || len(l.find("ul")) != 2 {
		t.Errorf("numbered and dashed items share a list: %+v", tr[0])
	}
	if l := mdAll(tr[1]); len(l.find("li")) != 0 || l.text() != "007. bond\n99999999999. large" {
		t.Errorf("numbers that would be drawn differently: %+v", tr[1])
	}
}

func TestMarkdownOnHostileInputIsFastAndBounded(t *testing.T) {
	e, thread := mdSetup(t)
	const n = 16 * 1024
	hostile := []string{
		strings.Repeat(">", n),
		strings.Repeat("> ", n/2),
		strings.Repeat("*", n),
		strings.Repeat("`", n),
		strings.Repeat("[", n),
		strings.Repeat("[a](", n/4),
		strings.Repeat("*a ", n/3),
		strings.Repeat("**a ", n/4),
		strings.Repeat("`a ", n/3),
		strings.Repeat("- ", n/2),
		strings.Repeat("- a\n  - b\n", n/10),
		strings.Repeat("```\n", n/4),
		strings.Repeat("| a |\n", n/6),
		strings.Repeat("|-|", n/3),
		strings.Repeat(" ", n) + "x",
		strings.Repeat("# ", n/2),
		strings.Repeat("> ", 50) + strings.Repeat("a *b ", n/10),
		strings.Repeat("![", n/2),
	}
	got := mdRun(t, e, nil, hostile, thread)
	for i, h := range got.MD.Hostile {
		if h.MS > 2000 {
			t.Errorf("hostile input %d (%d bytes) took %d ms", i, h.Len, h.MS)
		}
		if h.Count > 8*h.Len+100 || h.Depth > 24 {
			t.Errorf("hostile input %d (%d bytes) made %d nodes, %d deep", i, h.Len, h.Count, h.Depth)
		}
	}
}

func TestMarkdownPageShowsMessagesAsMarkdownAndNeverARequestOrAChoice(t *testing.T) {
	e, thread := mdSetup(t)
	got := mdRun(t, e, nil, nil, thread)
	p := got.Page
	has := func(ss []string, x string) bool {
		for _, s := range ss {
			if s == x {
				return true
			}
		}
		return false
	}
	if !has(p.Stream.Tags, "div") || !strings.HasPrefix(p.Stream.Text, "Heading") || !has(p.Stream.Tags, "strong") || has(p.Stream.Tags, "b") || has(p.Stream.Tags, "a") {
		t.Errorf("the stream message: %+v", p.Stream)
	}
	if !strings.Contains(p.Stream.Text, "<b>x</b>") || !strings.Contains(p.Stream.Text, "a [http://e.example/x]") {
		t.Errorf("the stream message text: %q", p.Stream.Text)
	}
	if p.Stream.Link != "Show as written" {
		t.Errorf("the toggle: %q", p.Stream.Link)
	}
	// Show as written: the escaped text exactly, no element made of it, and
	// it stays so when the stream is drawn again.
	if p.Written.Link != "Show formatted" || has(p.Written.Tags, "strong") || has(p.Written.Tags, "p") ||
		!strings.Contains(p.Written.Text, "# Heading\n\n**bold** text <b>x</b> [a](http://e.example/x)") {
		t.Errorf("as written: %+v", p.Written)
	}
	if p.WrittenKept.Link != "Show formatted" || has(p.WrittenKept.Tags, "strong") {
		t.Errorf("as written, after the stream was drawn again: %+v", p.WrittenKept)
	}
	if p.Formatted.Link != "Show as written" || !has(p.Formatted.Tags, "strong") {
		t.Errorf("formatted again: %+v", p.Formatted)
	}
	// The question card is drawn as markdown, with the toggle in its first line.
	if !has(p.Question.Tags, "ul") || p.Question.Link != "Show as written" || !strings.Contains(p.Question.Text, "Ask") {
		t.Errorf("the question card: %+v", p.Question)
	}
	// What a person approves, and the choices, stay literal text.
	if has(p.Request.Tags, "strong") || has(p.Request.Tags, "code") || has(p.Request.Tags, "em") || !strings.Contains(p.Request.Text, "**not bold** `code` # not a heading") {
		t.Errorf("the request card must show its text as typed: %+v", p.Request)
	}
	if len(p.Choices) != 1 || p.Choices[0] != "**yes**" {
		t.Errorf("choices: %q", p.Choices)
	}
	if !has(got.Page.ThreadTags, "strong") {
		t.Errorf("the thread view is not drawn as markdown: %v", got.Page.ThreadTags)
	}
}

func TestMarkdownRendersAnUnchangedMessageOnlyOnce(t *testing.T) {
	e, thread := mdSetup(t)
	got := mdRun(t, e, nil, nil, thread)
	if got.MD.RendersOnRedraw != 0 {
		t.Errorf("the stream and the cards drawn again rendered markdown %d times; an unchanged message at its version is not rendered again", got.MD.RendersOnRedraw)
	}
}

func TestMarkdownScriptHasNoWayToMakeMarkupOrALink(t *testing.T) {
	src, err := os.ReadFile("static/markdown.js")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(src), "\n"); n >= 250 {
		t.Errorf("markdown.js is %d lines, want under 250", n)
	}
	for _, bad := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "DOMParser", "createContextualFragment", "eval(", "Function(", "document.write", "\"href\"", "\"src\"", "setAttribute(\"on", "\"a\"", "\"img\"", "import("} {
		if strings.Contains(string(src), bad) {
			t.Errorf("markdown.js holds %q", bad)
		}
	}
	for _, f := range []string{"static/app.js"} {
		app, _ := os.ReadFile(f)
		if regexp.MustCompile(`innerHTML|insertAdjacentHTML`).Match(app) {
			t.Errorf("%s writes markup", f)
		}
	}
}

func TestMarkdownShownAsWrittenKeepsEveryNewlineAndSpace(t *testing.T) {
	e, thread := mdSetup(t)
	p := mdRun(t, e, nil, nil, thread).Page
	// A body shown as written must not keep the md class, whose white-space
	// collapses runs of blanks and newlines; plain bodies are pre-wrap.
	for name, cls := range map[string]string{"stream": p.Written.Cls, "thread": p.ThreadAfter.Cls, "card": p.CardWritten.Cls} {
		if strings.Contains(" "+cls+" ", " md ") {
			t.Errorf("%s: shown as written with class %q", name, cls)
		}
	}
	css, _ := os.ReadFile("static/style.css")
	if !regexp.MustCompile(`(?m)^\.qcard \.txt, \.body \{[^}]*white-space: pre-wrap`).Match(css) {
		t.Errorf("style.css: .body and .txt are not pre-wrap")
	}
}

func TestEveryMarkdownClassHasAStyle(t *testing.T) {
	js, err := os.ReadFile("static/markdown.js")
	if err != nil {
		t.Fatal(err)
	}
	css, err := os.ReadFile("static/style.css")
	if err != nil {
		t.Fatal(err)
	}
	classes := regexp.MustCompile(`"(md-[a-z]+)"`).FindAllSubmatch(js, -1)
	if len(classes) == 0 {
		t.Fatal("markdown.js sets no class")
	}
	for _, c := range classes {
		if !strings.Contains(string(css), "."+string(c[1])+" {") {
			t.Errorf("style.css has no rule for .%s", c[1])
		}
	}
}

func TestMarkdownEachViewKeepsItsOwnShowAsWrittenChoice(t *testing.T) {
	e, thread := mdSetup(t)
	p := mdRun(t, e, nil, nil, thread).Page
	// The stream's copy was shown as written; the thread opened after it
	// starts formatted, and its own click does not change the stream's copy.
	if p.Thread.Link != "Show as written" {
		t.Errorf("the thread view followed the stream's choice: link %q", p.Thread.Link)
	}
	if p.ThreadAfter.Link != "Show formatted" {
		t.Errorf("the thread's own click: %+v", p.ThreadAfter)
	}
	if p.StreamAfterThread.Link != "Show formatted" {
		t.Errorf("the stream's copy changed with the thread's click: %+v", p.StreamAfterThread)
	}
	// The stream's copy of the question was shown as written; its card was not.
	if p.CardAfterStreamToggle.Link != "Show as written" {
		t.Errorf("the card followed the stream's choice: %+v", p.CardAfterStreamToggle)
	}
	if p.CardWritten.Link != "Show formatted" || !strings.Contains(p.CardWritten.Text, "## Ask\n- one\n- two") {
		t.Errorf("the card's own click: %+v", p.CardWritten)
	}
}

// drawn is the text of the nodes as read: an item keeps its typed number
// (the value attribute), an info string, a link's brackets and all.
func (n mdNode) drawn() string {
	if n.Tag == "" {
		return n.T
	}
	s := ""
	if n.Tag == "li" && n.Value != "" {
		s += n.Value + "."
	}
	for _, k := range n.Kids {
		s += k.drawn()
	}
	return s
}

func TestMarkdownFencesAreClosedOnlyByTheirOwnLine(t *testing.T) {
	e, thread := mdSetup(t)
	got := mdRun(t, e, []string{
		"```js\nfoo\n```x\nbar\n```",
		"````\n```\n````",
		"```\ncode\n```   \nafter",
		"```py\nnever closed",
		"``` a`b\nnot a fence\n```",
		"```\nshort\n``\n```",
		"```\ncode\n  ```\nafter",
	}, nil, thread)
	tr := got.MD.Trees
	pre := mdAll(tr[0]).find("pre")
	if len(pre) != 1 || pre[0].text() != "foo\n```x\nbar" {
		t.Errorf("a code line starting with three backticks ended the fence: %+v", tr[0])
	}
	if !strings.Contains(mdAll(tr[0]).drawn(), "js") || len(mdAll(tr[0]).find("div")) == 0 {
		t.Errorf("the info string was not shown: %q", mdAll(tr[0]).drawn())
	}
	infos := 0
	for _, d := range mdAll(tr[0]).find("div") {
		if strings.Contains(d.Cls, "md-info") && d.text() == "js" {
			infos++
		}
	}
	if infos != 1 {
		t.Errorf("want the info string in one md-info element: %+v", tr[0])
	}
	if pre := mdAll(tr[1]).find("pre"); len(pre) != 1 || pre[0].text() != "```" {
		t.Errorf("a four-backtick fence holds a three-backtick line: %+v", tr[1])
	}
	if pre := mdAll(tr[2]).find("pre"); len(pre) != 1 || pre[0].text() != "code" || !strings.Contains(mdAll(tr[2]).text(), "after") {
		t.Errorf("trailing blanks on a closing fence: %+v", tr[2])
	}
	if len(mdAll(tr[3]).find("pre")) != 0 || mdAll(tr[3]).text() != "```py\nnever closed" {
		t.Errorf("an unclosed fence shows as typed: %q", mdAll(tr[3]).text())
	}
	if len(mdAll(tr[4]).find("pre")) != 0 || !strings.Contains(mdAll(tr[4]).text(), "not a fence") {
		t.Errorf("an opening line with a backtick in its info is not a fence: %+v", tr[4])
	}
	if pre := mdAll(tr[5]).find("pre"); len(pre) != 1 || pre[0].text() != "short\n``" {
		t.Errorf("a shorter run does not close: %+v", tr[5])
	}
	if pre := mdAll(tr[6]).find("pre"); len(pre) != 1 || pre[0].text() != "code" || !strings.Contains(mdAll(tr[6]).text(), "after") {
		t.Errorf("blanks before a closing fence: %+v", tr[6])
	}
}

func TestMarkdownLinkUrlKeepsBalancedParenthesesOrShowsAsTyped(t *testing.T) {
	e, thread := mdSetup(t)
	got := mdRun(t, e, []string{
		"[manual](https://example.com/a_(b)) rest",
		"[m](http://x/(a) tail",
		"[m](http://x/a)) tail",
		"[m](http://x/((a)(b))) t",
	}, nil, thread)
	want := []string{
		"manual [https://example.com/a_(b)] rest",
		"[m](http://x/(a) tail",
		"m [http://x/a]) tail",
		"m [http://x/((a)(b))] t",
	}
	for i, w := range want {
		if g := mdAll(got.MD.Trees[i]).text(); g != w {
			t.Errorf("input %d: drawn %q, want %q", i, g, w)
		}
	}
}

func TestMarkdownOnceTheBudgetIsSpentTheRestShowsAsTyped(t *testing.T) {
	e, thread := mdSetup(t)
	in := strings.Repeat("[", 16*1024) + "\n\n# Heading\n\n- item\n\n```\ncode\n```"
	got := mdRun(t, e, []string{in}, nil, thread)
	tr := mdAll(got.MD.Trees[0])
	for _, tag := range []string{"pre", "ul", "li"} {
		if len(tr.find(tag)) != 0 {
			t.Errorf("a %s was drawn after the budget was spent", tag)
		}
	}
	for _, n := range got.MD.Trees[0] {
		if n.Role == "heading" {
			t.Errorf("a heading was drawn after the budget was spent")
		}
	}
	if !strings.HasSuffix(tr.text(), "\n# Heading\n\n- item\n\n```\ncode\n```") {
		t.Errorf("the rest is not shown as typed: %q", tr.text()[len(tr.text())-60:])
	}
}

// The marks the renderer may take from the text. Everything else a sender
// typed, which is not blank, must be drawn, in order:
//   - '#' (heading level) and '>' (quote), '|' and the separator row's '-'
//     and ':' (table), '-' '*' (bullet, rule, bold, italic), '`' (fences and
//     inline code), '[' ']' '(' ')' (a link is drawn as label [url], so
//     these two kinds of bracket are the only ones it may change), '.' only
//     with a number, which is kept by the value attribute.
const mdMarks = "#>|-:*`[]()"

// mdLost reports the first non-blank character of escaped that is not a mark
// and is not found in order in drawn, or "".
func mdLost(escaped, drawn string) string {
	blank := func(r rune) bool { return r == ' ' || r == '\n' || r == '\t' }
	var e, d []rune
	for _, r := range escaped {
		if !blank(r) {
			e = append(e, r)
		}
	}
	for _, r := range drawn {
		if !blank(r) {
			d = append(d, r)
		}
	}
	p := 0
	for i, c := range e {
		for p < len(d) && d[p] != c && strings.ContainsRune("[]", d[p]) {
			p++ // a bracket the link drawing added
		}
		if p < len(d) && d[p] == c {
			p++
			continue
		}
		if strings.ContainsRune(mdMarks, c) {
			continue
		}
		return string(e[max(0, i-8):min(len(e), i+8)])
	}
	return ""
}

func mdGenerated(n int) []string {
	rng := rand.New(rand.NewSource(7))
	pieces := []string{"word", "two words", "x_y", "a.b", "3", "12.", "1. ", "- ", "* ", "# ", "###### ", "> ", ">> ", "|", " | ", "|---|", "---", "-", "**", "*", "`", "``", "```", "```go", "````", "[a](http://x/y)", "[b](http://x/(c))", "[", "](", ")", "(", "<b>", "</i>", "&amp;", "\\", "~", "_u_", "\n", "\n", "\n\n", "  ", "\t", "é", "日本", "\u202e", "\x1b"}
	out := make([]string, n)
	for i := range out {
		var b strings.Builder
		for k := 0; k < 3+rng.Intn(40); k++ {
			b.WriteString(pieces[rng.Intn(len(pieces))])
			if rng.Intn(3) == 0 {
				b.WriteByte(' ')
			}
		}
		out[i] = b.String()
	}
	return out
}

func TestMarkdownNeverLosesACharacterTheSenderTypedThatIsNotAMark(t *testing.T) {
	e, thread := mdSetup(t)
	inputs := []string{
		"# Title\n\n1. one\n2. two\n10. ten\n- a\n  - b\n  3. c",
		"```js\nfoo\n```x\nbar\n```",
		"| a | b |\n|:-:|---|\n| 1 | 2 |\n| 3 | 4 | 5 |",
		"[manual](https://example.com/a_(b)) and [x](y z) and ![i](u)",
		"**bold *nested* more** and *it* and `co*de` and **unclosed",
		"> q1\n>> q2\n> back\n\ntext --- text\n----",
		"a  b   c\n  indented\n\ttabbed",
		"2 * 3 * 4 and a_b_c and 5 > 3 and x|y and 1.5 and 3.",
	}
	inputs = append(inputs, mdGenerated(400)...)
	got := mdRun(t, e, inputs, nil, thread)
	bad := 0
	for i, in := range inputs {
		drawn := mdAll(got.MD.Trees[i]).drawn()
		if lost := mdLost(got.MD.Escaped[i], drawn); lost != "" {
			bad++
			if bad <= 8 {
				t.Errorf("input %q\n  drawn %q\n  lost near %q", in, drawn, lost)
			}
		}
	}
	if bad > 8 {
		t.Errorf("%d inputs lost characters in all", bad)
	}
}

// The marks the property test lets the renderer drop are dropped only where
// they are marks: one line of words with the same punctuation in the middle
// of it (no emphasis pair, no line start) is drawn exactly as typed.
func TestMarkdownDrawsPunctuationInsideAPlainLineExactlyAsTyped(t *testing.T) {
	e, thread := mdSetup(t)
	rng := rand.New(rand.NewSource(11))
	pieces := []string{"word", "(b)", "[y]", "p|q", "m:", "5", ">", "3", "-", "#", "a.b", "1.", "x_y", "(", ")", "]", "[", "|", ":", "--", "->", "=>", "&amp;", "<i>", "\\", "~", "é"}
	var inputs []string
	for i := 0; i < 300; i++ {
		parts := []string{"start"}
		for k := 0; k < 2+rng.Intn(12); k++ {
			parts = append(parts, pieces[rng.Intn(len(pieces))])
		}
		inputs = append(inputs, strings.Join(parts, " "))
	}
	got := mdRun(t, e, inputs, nil, thread)
	for i, in := range inputs {
		if g, w := strings.ReplaceAll(mdAll(got.MD.Trees[i]).drawn(), " ", ""), strings.ReplaceAll(in, " ", ""); g != w {
			t.Errorf("input %q drawn as %q", in, mdAll(got.MD.Trees[i]).drawn())
			return
		}
	}
}

func TestMarkdownAnUnclosedFenceAndTheRestOfItsBlockShowAsTyped(t *testing.T) {
	e, thread := mdSetup(t)
	in := "before\n\n```py\n**not bold** `not code` [a](b)\n- not a list\n# not a heading"
	got := mdRun(t, e, []string{in, "> ```\n> **x** `y`"}, nil, thread)
	all := mdAll(got.MD.Trees[0])
	if !strings.HasSuffix(all.text(), "```py\n**not bold** `not code` [a](b)\n- not a list\n# not a heading") {
		t.Errorf("drawn %q", all.text())
	}
	for _, tag := range []string{"strong", "code", "ul", "li", "pre"} {
		if len(all.find(tag)) != 0 {
			t.Errorf("a %s was drawn inside an unclosed fence", tag)
		}
	}
	if q := mdAll(got.MD.Trees[1]); len(q.find("strong")) != 0 || len(q.find("code")) != 0 || !strings.Contains(q.text(), "**x** `y`") {
		t.Errorf("an unclosed fence in a quote: %q", q.text())
	}
}

func TestMarkdownLinkUrlWithAnyBlankShowsAsTyped(t *testing.T) {
	e, thread := mdSetup(t)
	got := mdRun(t, e, []string{"[m](http://x/a\u00a0b) t", "[m](http://x/a\u2003b) t", "[m](http://x/a\u3000b) t"}, nil, thread)
	for i, tr := range got.MD.Trees {
		if x := mdAll(tr).text(); strings.Contains(x, "m [") {
			t.Errorf("input %d: drawn as a link: %q", i, x)
		}
	}
}

func TestMarkdownBudgetSpentInAListATableOrAQuoteTheRemainingLinesShowAsTyped(t *testing.T) {
	e, thread := mdSetup(t)
	long := strings.Repeat("[", 16*1024)
	got := mdRun(t, e, []string{
		"- " + long + "\n- **b** x\n  - `c`\n1. d *e*",
		"| a |\n|---|\n| " + long + " |\n| **b** |\n| `c` |",
		"> " + long + "\n> # Head\n> - item\n> **b**",
	}, nil, thread)
	l := mdAll(got.MD.Trees[0])
	if len(l.find("li")) != 1 || len(l.find("strong")) != 0 || len(l.find("code")) != 0 || len(l.find("em")) != 0 || !strings.HasSuffix(l.text(), "- **b** x\n  - `c`\n1. d *e*") {
		t.Errorf("a list: li %d, drawn tail %q", len(l.find("li")), l.text()[len(l.text())-40:])
	}
	tb := mdAll(got.MD.Trees[1])
	if len(tb.find("tr")) != 2 || len(tb.find("strong")) != 0 || len(tb.find("code")) != 0 || !strings.HasSuffix(tb.text(), "| **b** |\n| `c` |") {
		t.Errorf("a table: tr %d, drawn tail %q", len(tb.find("tr")), tb.text()[len(tb.text())-30:])
	}
	q := mdAll(got.MD.Trees[2])
	for _, n := range q.find("div") {
		if n.Role == "heading" {
			t.Errorf("a heading was drawn in a quote after the budget was spent")
		}
	}
	if len(q.find("ul")) != 0 || len(q.find("strong")) != 0 || !strings.HasSuffix(q.text(), "# Head\n- item\n**b**") {
		t.Errorf("a quote: %q", q.text()[len(q.text())-30:])
	}
}
