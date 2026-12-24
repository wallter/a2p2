package harness

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUninstallKeepsTheRecordWhenMcpRemoveFails(t *testing.T) {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	reg := filepath.Join(append([]string{o.HomeDir}, specs["claude"].mcpFile...)...)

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

func TestUninstallRetriesAfterTheRegistrationCouldNotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file of mode 0")
	}
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	reg := filepath.Join(append([]string{o.HomeDir}, specs["claude"].mcpFile...)...)
	inner := fakeCLI(o.HomeDir)
	o.Run = func(cli string, args ...string) error {
		if len(args) >= 2 && args[1] == "remove" {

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
