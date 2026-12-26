package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
)

func TestBackupRestoreAsTypedNamesTheMachineAndRefusesAHomeInUse(t *testing.T) {
	t.Parallel()
	source := wholeDaemon(t)
	node := callOf[localapi.Status](t, source, "status", localapi.Empty{}).Node
	file := filepath.Join(t.TempDir(), "home.tar")
	if _, err := daemon.Backup(t.Context(), source.home, file); err != nil {
		t.Fatal(err)
	}
	restore := func(home string, args ...string) (string, error) {
		t.Helper()
		var out bytes.Buffer
		c := newCmd(t.Context(), "backup")
		c.home, c.out, c.errOut = home, &out, &out
		err := backupCmd(c, append(args, "--restore", file))
		return out.String(), err
	}

	empty := filepath.Join(t.TempDir(), "new")
	out, err := restore(empty)
	if err != nil || !strings.HasPrefix(out, "restored into "+empty+": this is now machine "+node[:8]+"\n") ||
		!strings.Contains(out, onePlace) || !strings.Contains(out, "a2p2 status starts it") {
		t.Fatalf("restore: %q %v", out, err)
	}

	other := filepath.Join(t.TempDir(), "json")
	out, err = restore(other, "--json")
	var got struct{ Home, Node string }
	if jsonErr := json.Unmarshal([]byte(out), &got); err != nil || jsonErr != nil || got.Home != other || got.Node != node {
		t.Fatalf("restore --json: %q %v %v", out, err, jsonErr)
	}

	for used, want := range map[string]string{empty: "already holds an a2p2 home", source.home: "a daemon runs in"} {
		out, err := restore(used)
		if err == nil || !strings.Contains(err.Error(), want) || out != "" {
			t.Errorf("over %s: %q %v, want %q", used, out, err, want)
		}
	}
}
