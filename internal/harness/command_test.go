package harness

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestHookCmdShellSafe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs the hook command with sh")
	}
	for _, dir := range []string{"plain", "with space", "$(touch x)", "back`touch x`tick", `dq"uote`, "sq'uote", `both"'$HOME`} {
		work := t.TempDir()
		d := filepath.Join(work, dir)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		bin := filepath.Join(d, "a2p2")
		os.WriteFile(bin, []byte("#!/bin/sh\necho ran \"$@\"\n"), 0o755)
		cmd := hookCmd("claude", "Stop", Options{Binary: bin})
		c := exec.Command("sh", "-c", cmd)
		c.Dir = t.TempDir()
		out, err := c.CombinedOutput()
		if err != nil || string(out) != "ran hook --harness claude --event Stop\n" {
			t.Fatalf("%q: %v %q", dir, err, out)
		}
		if ents, _ := os.ReadDir(c.Dir); len(ents) != 0 {
			t.Fatalf("%q: side effect %v", dir, ents)
		}
		if !isOurs("claude", cmd) {
			t.Errorf("%q: own command not recognised: %s", dir, cmd)
		}
	}
}

func TestOwnershipIsExact(t *testing.T) {
	for _, c := range []string{
		"my-wrapper hook --harness claude --event Stop",
		"echo a2p2 hook --harness claude --event Stop",
		"/opt/a2p2 hook --harness claude --event Stop; rm -rf x",
		"/opt/a2p2 hook --harness codex --event Stop",
	} {
		if isOurs("claude", c) {
			t.Errorf("claimed foreign command %q", c)
		}
	}
	for _, c := range []string{
		"/opt/a2p2 hook --harness claude --event Stop",
		`"/old path/a2p2" hook --harness claude --event UserPromptSubmit`,
		`'/it'\''s/a2p2' hook --harness claude --event Stop`,
	} {
		if !isOurs("claude", c) {
			t.Errorf("missed own command %q", c)
		}
	}
	o, _ := setup(t)
	p := hookPath("claude", o)

	body := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"my-wrapper hook --harness claude --event Stop"},{"type":"command","command":"/opt/a2p2 hook --harness claude --event Stop"}]}]}}`
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(body), 0o600)
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	if _, err := Uninstall("claude", o); err != nil {
		t.Fatal(err)
	}
	want := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"my-wrapper hook --harness claude --event Stop"}]}]}}`
	if !reflect.DeepEqual(readJSON(t, p), func() any { var v any; json.Unmarshal([]byte(want), &v); return v }()) {
		b, _ := os.ReadFile(p)
		t.Fatalf("the Stop hook an earlier a2p2 wrote was not removed as its own, or user hooks changed: %s", b)
	}
}
