package web

import (
	"os/exec"
	"testing"
)

func TestTheTitleCountsWhatWaitsForThePersonAlsoInAHiddenTab(t *testing.T) {
	t.Parallel()
	cmd := exec.Command(needNode(t), "testdata/page_harness.js", "static/index.html", "static/app.js", "", "", "title")
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "ok" {
		t.Fatalf("title: %v\n%s", err, out)
	}
}
