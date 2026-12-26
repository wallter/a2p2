package door

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// signinPage runs the scripts of the sign-in in a browser that has neither
// AbortSignal.timeout nor AbortSignal.any.
const signinPage = `
const all = {}, el = (id) => all[id] ||= { textContent: "", hidden: true, addEventListener() {} };
const box = { console, AbortController, Error, JSON, Math, setTimeout: () => 0, clearTimeout() {},
  document: { getElementById: el, body: { dataset: {} }, addEventListener() {} }, history: {}, location: { search: "" },
  matchMedia: () => ({ matches: false, addEventListener() {} }),
  fetch: async () => ({ ok: true, json: async () => ({ state: "waiting", code: "AB12CD", seconds: 600 }) }) };
require("node:vm").runInNewContext(require("node:fs").readFileSync(0, "utf8"), box);
setTimeout(() => console.log(el("code").textContent + "|" + el("state").textContent), 20);`

func TestTheSignInShowsItsCodeInAnOlderBrowser(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("A2P2_REQUIRE_NODE") != "" {
			t.Fatal("A2P2_REQUIRE_NODE is set and node is not on PATH")
		}
		t.Skip("node is not on PATH")
	}
	p := newEnv(t).phone()
	_, page := p.do("GET", "/", nil)
	var scripts strings.Builder
	for _, m := range regexp.MustCompile(`<script src="([^"]+)"`).FindAllStringSubmatch(page, -1) {
		c, src := p.do("GET", m[1], nil)
		if c != 200 {
			t.Fatalf("%s: %d", m[1], c)
		}
		scripts.WriteString(src)
	}
	cmd := exec.Command(node, "-e", signinPage)
	cmd.Stdin = strings.NewReader(scripts.String())
	if out, err := cmd.CombinedOutput(); err != nil || !strings.HasPrefix(string(out), "AB12CD|Waiting for a yes") {
		t.Fatalf("%v\n%s", err, out)
	}
}
