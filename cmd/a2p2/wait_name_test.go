package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestWaitTakesItsNameFromAnAgentsShellAsInboxDoes(t *testing.T) {
	env := map[string]string{}
	old := getenv
	getenv = func(k string) string { return env[k] }
	t.Cleanup(func() { getenv = old })
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, false, "", "wait", "--wait", "1"); !errors.Is(err, errUsage) {
		t.Fatalf("outside an agent's shell: %v", err)
	}
	env["CLAUDECODE"], env["CLAUDE_PROJECT_DIR"] = "1", "/work/proj"
	for name, want := range map[string]string{"": "claude-proj", "lead": "lead"} {
		env["A2P2_NAME"] = name
		c := newCmd(t.Context(), "wait")
		var out, errOut bytes.Buffer
		c.cl, c.out, c.errOut, c.home = d.cl, &out, &errOut, d.home
		err := waitCmd(c, []string{"--wait", "1"})
		if !errors.Is(err, errWaitRanOut) || !strings.Contains(out.String(), "for "+want+" ") || strings.Count(errOut.String(), "acting as "+want+"@") != 1 {
			t.Fatalf("%q: %q %q %v", want, out.String(), errOut.String(), err)
		}
	}
	for _, args := range [][]string{{"--as", ""}, {"--person"}} {
		if _, _, err := d.run(t, false, "", "wait", append(args, "--wait", "1")...); !errors.Is(err, errUsage) {
			t.Errorf("%v: %v", args, err)
		}
	}
}
