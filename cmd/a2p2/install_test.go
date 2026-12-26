package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/harness"
)

func TestAFailedInstallWithJSONHasAnErrorField(t *testing.T) {
	old := executablePath
	executablePath = func() (string, error) { return "/opt/bin/a2p2", nil }
	t.Cleanup(func() { executablePath = old })
	var out strings.Builder
	c := newCmd(context.Background(), "install")
	c.out = &out
	err := runInstall(c, "install", []string{"claude", "--json"}, func(string, harness.Options) (string, error) {
		return "did a part", errors.New("hook write failed")
	})
	var got installReport
	if uerr := json.Unmarshal([]byte(out.String()), &got); uerr != nil {
		t.Fatalf("%q: %v", out.String(), uerr)
	}
	if got.Report != "did a part" || got.Error != "hook write failed" || got.Code == "" {
		t.Errorf("json %+v", got)
	}
	if !errors.As(err, new(reported)) || exitStatus(err) == 0 {
		t.Errorf("err %T %v", err, err)
	}
}

func TestTheLinesOfAHarnessProgramStayLines(t *testing.T) {
	err := harness.Lines(errors.New("claude mcp add failed: one\r\ntwo \x1b[31m"))
	got := errorText(err)
	want := "claude mcp add failed: one\n  two " + `\u{1b}[31m`
	if got != want {
		t.Errorf("%q, want %q", got, want)
	}
	if got := errorText(errors.New("a\nb")); strings.Contains(got, "\n") {
		t.Errorf("any other text keeps one line: %q", got)
	}
}
