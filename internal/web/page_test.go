package web

import (
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"testing"
)

// The page's scripts run in Node: testdata/page_harness.js.

func needNode(t testing.TB) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the page harness is not run on Windows")
	}
	bin, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("A2P2_REQUIRE_NODE") != "" {
			t.Fatal("A2P2_REQUIRE_NODE is set and node is not on PATH")
		}
		t.Skip("node is not on PATH: the page scripts were not run (make web-js reports this too)")
	}
	return bin
}

func pageCmd(t testing.TB, args ...string) *exec.Cmd {
	t.Helper()
	return exec.Command(needNode(t), append([]string{"testdata/page_harness.js"}, args...)...)
}

// runScenario runs one of testdata/page, which needs no server.
func runScenario(t *testing.T, name string) {
	t.Helper()
	if out, err := pageCmd(t, name).CombinedOutput(); err != nil || string(out) != "ok" {
		t.Fatalf("%s: %v\n%s", name, err, out)
	}
}

var pageScript = regexp.MustCompile(`<script src="/([a-z]+\.js)"></script>`)

// pageScripts are the scripts of the page in the order index.html loads them.
func pageScripts(t testing.TB) []string {
	t.Helper()
	html, err := assets.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range pageScript.FindAllSubmatch(html, -1) {
		names = append(names, string(m[1]))
	}
	return names
}

func pageSource(t testing.TB) string {
	t.Helper()
	out := ""
	for _, name := range pageScripts(t) {
		b, err := assets.ReadFile("static/" + name)
		if err != nil {
			t.Fatal(err)
		}
		out += string(b)
	}
	return out
}
