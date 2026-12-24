package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDoctorListsProcessesOlderThanTheBinary(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "a2p2")
	now := time.Now()
	if err := os.WriteFile(binary, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(binary, now, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	real, realExe, realHome := listProcesses, executableOf, homeOf
	defer func() { listProcesses, executableOf, homeOf = real, realExe, realHome }()
	homeOf = func(pid string) (string, bool) {
		switch pid {
		case "17": // works in another home
			return "/elsewhere", true
		case "12": // the system does not tell
			return "", false
		}
		return "/mine", true
	}
	executableOf = func(pid string) (string, error) {
		if pid == "16" { // another installation, run by its bare name
			return "/other/a2p2", nil
		}
		if pid == "18" { // went over to the installed one
			return binary, nil
		}
		return "", os.ErrPermission
	}
	listProcesses = func(context.Context) ([]byte, error) {
		return []byte("  11  1-02:00:00 " + binary + " mcp\n" +
			"  12    02:00:00 a2p2 wait --as bob\n" +
			"  13       05:00 " + binary + " mcp\n" + // started since
			"  14  1-00:00:00 /other/a2p2 mcp\n" +
			"  15  1-00:00:00 " + binary + " daemon\n" +
			"  16  1-00:00:00 a2p2 wait\n" +
			"  17  1-00:00:00 " + binary + " wait\n" +
			"  18  1-00:00:00 " + binary + " mcp\n"), nil
	}
	var got []string
	for _, c := range staleChecks(t.Context(), binary, "/mine/", now) {
		got = append(got, c.Name+": "+c.Info+" / "+c.Fix)
	}
	want := []string{
		"old MCP server: warning: pid 11 started before this a2p2 was installed / nothing: its next tool call takes the installed version. If calls are refused, reconnect the a2p2 MCP server in that session",
		"old a2p2 wait: warning: pid 12 started before this a2p2 was installed (maybe of another A2P2_HOME) / stop it (kill 12) and run the wait again",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s", strings.Join(got, "\n"))
	}
}
