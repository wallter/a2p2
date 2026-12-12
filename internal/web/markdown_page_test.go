package web

import (
	"bufio"
	"encoding/json"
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
}

type mdResult struct {
	Errors []string `json:"errors"`
	MD     struct {
		Trees   [][]mdNode `json:"trees"`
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
		"a ‮ b \x1b[2K c",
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
	if got := mdAll(tr[11]).text(); strings.ContainsAny(got, "‮\x1b") || !strings.Contains(got, `\u{202e}`) {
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
