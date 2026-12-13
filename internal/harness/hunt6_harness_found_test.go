package harness

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// I2: Uninstall removes exactly what Install added, so the home is as it
// was. When the harness CLI's "mcp remove" fails, the MCP server a2p2
// registered stays in the harness's file, yet uninstall drops the install
// record and reports success: running uninstall again then says a2p2 did
// not install into the harness and removes nothing, so the registration
// can never be undone through a2p2. The record must be kept for the retry,
// as it is when the CLI is not on PATH (harness.go, "The install record is
// kept: run uninstall again once <cli> is back").
func TestUninstallKeepsTheRecordWhenMcpRemoveFails(t *testing.T) {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	reg := filepath.Join(append([]string{o.HomeDir}, mcpFiles["claude"]...)...)
	// A claude CLI that fails this one remove, leaving the registration in
	// place: a locked or broken config file, as the code itself expects
	// ("mcp remove reported: ...").
	inner := fakeCLI(o.HomeDir)
	o.Run = func(cli string, args ...string) error {
		if len(args) >= 2 && args[1] == "remove" {
			return errors.New("boom")
		}
		return inner(cli, args...)
	}
	if _, err := Uninstall("claude", o); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if b, err := os.ReadFile(reg); err != nil || !strings.Contains(string(b), `"a2p2"`) {
		t.Fatalf("the registration a2p2 added is gone (%v), nothing left to retry: %s", err, b)
	}
	r, err := loadRecord("claude", o)
	if err != nil {
		t.Fatal(err)
	}
	if r == nil {
		t.Fatal("mcp remove failed and the MCP server is still registered with claude, " +
			"but the install record was dropped: a second uninstall says a2p2 did not " +
			"install into claude and removes nothing, so the registration cannot be undone")
	}
}

// When mcp remove fails and the harness's file cannot be read to see
// whether a2p2 is still registered, uninstall fails and keeps the record;
// once the file is readable and mcp remove works, a second uninstall
// removes the entry and the record (I2, review 14).
func TestUninstallRetriesAfterTheRegistrationCouldNotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file of mode 0")
	}
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	reg := filepath.Join(append([]string{o.HomeDir}, mcpFiles["claude"]...)...)
	inner := fakeCLI(o.HomeDir)
	o.Run = func(cli string, args ...string) error {
		if len(args) >= 2 && args[1] == "remove" {
			// fails, and the file cannot be read for a while
			if err := os.Chmod(reg, 0); err != nil {
				return err
			}
			return errors.New("boom")
		}
		return inner(cli, args...)
	}
	if _, err := Uninstall("claude", o); err == nil || !strings.Contains(err.Error(), "the install record is kept") {
		t.Fatalf("uninstall with the file unreadable: %v", err)
	}
	if r, err := loadRecord("claude", o); err != nil || r == nil {
		t.Fatalf("the record was dropped: %v", err)
	}
	if err := os.Chmod(reg, 0o600); err != nil {
		t.Fatal(err)
	}
	o.Run = inner
	if _, err := Uninstall("claude", o); err != nil {
		t.Fatalf("second uninstall: %v", err)
	}
	if b, _ := os.ReadFile(reg); strings.Contains(string(b), `"a2p2"`) {
		t.Fatalf("the registration stayed: %s", b)
	}
	if r, err := loadRecord("claude", o); err != nil || r != nil {
		t.Fatalf("the record stayed: %+v %v", r, err)
	}
}
