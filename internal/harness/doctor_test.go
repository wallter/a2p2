package harness

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestDoctor(t *testing.T) {
	o, _ := setup(t)
	o.LookPath = func(f string) (string, error) {
		if f != "claude" && f != "codex" {
			return "", errors.New("no")
		}
		return f, nil
	}
	o.Run = fakeCLI(o.HomeDir)
	cs := Doctor(o)

	if len(cs) != 2 || !cs[0].OK || !cs[1].OK || !strings.Contains(cs[0].Info, "a2p2 install claude") {
		t.Fatalf("before install: %+v", cs)
	}
	Install("claude", o)
	Install("codex", o)
	for _, c := range Doctor(o) {
		if !c.OK && c.Name != "codex wakes when idle" {
			t.Errorf("after install: %+v", c)
		}
	}
	o.Binary = "/new/a2p2"
	for _, c := range Doctor(o) {
		if strings.HasSuffix(c.Name, "wakes when idle") { // wakecheck_test.go
			continue
		}
		if c.Name == "codex tool approval" {
			continue
		}
		if c.OK || !strings.Contains(c.Info, "different") {
			t.Errorf("stale: %+v", c)
		}
	}
}

func TestDoctorSaysWhenAnInstalledHarnessIsNotOnPATH(t *testing.T) {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	if _, err := Install("opencode", o); err != nil {
		t.Fatal(err)
	}
	o.LookPath = func(string) (string, error) { return "", errors.New("no") }
	cs := Doctor(o)
	found := map[string]bool{}
	for _, c := range cs {
		if strings.HasPrefix(c.Name, "codex") {
			t.Errorf("codex never installed, but reported: %+v", c)
		}
		if (c.Name == "claude" || c.Name == "opencode") && !c.OK && c.Status == StatusNotChecked && strings.Contains(c.Info, "not on PATH") {
			found[c.Name] = true
		}
	}
	if !found["claude"] || !found["opencode"] {
		t.Fatalf("missing installed-but-missing checks: %+v", cs)
	}
}

func TestAnyConnectedIsFalseUntilAHarnessIsInstalled(t *testing.T) {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	o.LookPath = func(f string) (string, error) {
		if f != "claude" {
			return "", errors.New("no")
		}
		return f, nil
	}
	if AnyConnected(nil) || AnyConnected(Doctor(o)) {
		t.Fatalf("connected before install: %+v", Doctor(o))
	}
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	if !AnyConnected(Doctor(o)) {
		t.Fatalf("not connected after install: %+v", Doctor(o))
	}
	o.Binary = "/new/a2p2"
	if !AnyConnected(Doctor(o)) {
		t.Fatalf("a stale install counts as not connected: %+v", Doctor(o))
	}
}

func TestDoctorForCodexSaysTheHookIsInstalledAndMustBeApprovedInHooks(t *testing.T) {
	o, _ := setup(t)
	o.LookPath = func(f string) (string, error) {
		if f != "claude" && f != "codex" {
			return "", errors.New("no")
		}
		return f, nil
	}
	o.Run = fakeCLI(o.HomeDir)
	Install("claude", o)
	Install("codex", o)
	seen := map[string]string{}
	for _, c := range Doctor(o) {
		seen[c.Name] = c.Info
	}
	if got := seen["codex hook"]; !strings.Contains(got, "unread-notice hook installed in") || !strings.Contains(got, "approve both in /hooks") ||
		strings.Contains(got, "trusted") {
		t.Errorf("codex hook line: %q", got)
	}
	if got := seen["claude hook"]; strings.Contains(got, "/hooks") {
		t.Errorf("claude hook line: %q", got)
	}
}

func TestDoctorSaysWhetherTheHookOrTheMCPRegistrationIsMissing(t *testing.T) {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	o.LookPath = func(f string) (string, error) {
		if f != "claude" {
			return "", errors.New("no")
		}
		return f, nil
	}
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	check := func() (hook, reg Check) {
		cs := Doctor(o)
		if len(cs) != 3 {
			t.Fatalf("checks: %+v", cs)
		}
		return cs[0], cs[1]
	}
	if h, r := check(); !h.OK || !r.OK || !strings.Contains(r.Info, "registered") {
		t.Fatalf("installed: %+v %+v", h, r)
	}
	o.Run("claude", "mcp", "remove", "a2p2")
	if h, r := check(); !h.OK || r.OK || !strings.Contains(r.Info, "not registered") || r.Fix == "" {
		t.Fatalf("registration removed: %+v %+v", h, r)
	}
	o.Run("claude", mcpAdd("claude", o)...)
	p := hookPath("claude", o)
	os.WriteFile(p, []byte(`{"model":"x"}`), 0o600)
	if h, r := check(); h.OK || !strings.Contains(h.Info, "hook is missing") || !r.OK {
		t.Fatalf("hook removed: %+v %+v", h, r)
	}
	o.Binary = "/other/a2p2"
	if _, r := check(); r.OK || !strings.Contains(r.Info, "different") {
		t.Fatalf("other binary: %+v", r)
	}
}
