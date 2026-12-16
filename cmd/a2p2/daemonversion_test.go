package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/store"
)

func TestDaemonVersionNoteSaysOlderNewerOrDifferent(t *testing.T) {
	for _, c := range []struct {
		daemon, binary string
		cmp            int
		has            string
	}{
		{"v0.3.0", "v0.3.0", 0, ""},
		{"", "v0.3.0", 0, ""},
		{"v0.2.3", "v0.3.0", -1, "the daemon is older. Run a2p2 stop"},
		{"v0.3.1", "v0.3.0", 1, "the daemon is newer"},
		{"v0.10.0", "v0.9.0", 1, "the daemon is newer"},
		{"dev", "v0.3.0", 0, "they differ. Check which build"},
	} {
		cmp, line := daemonVersionNote(c.daemon, c.binary)
		if cmp >= 0 && strings.Contains(line, "a2p2 stop") {
			t.Errorf("suggested switching to a potentially older build: %s", line)
		}
		if cmp != c.cmp || (c.has == "") != (line == "") || !strings.Contains(line, c.has) {
			t.Errorf("%q vs %q: %d %q", c.daemon, c.binary, cmp, line)
		}
	}
}

// A daemon of another version than the binary: status prints one line
// saying so, and doctor fails for an older daemon (naming a2p2 stop) and
// only warns for a newer one.
func TestStatusAndDoctorSayWhenTheDaemonIsAnotherVersionThanTheBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("state directory modes are a Unix rule")
	}
	old := version
	version = "v0.3.0"
	t.Cleanup(func() { version = old })
	connectDaemon = func(context.Context, string) (*localapi.Client, error) {
		return nil, errors.New("the test's client is set")
	}
	t.Cleanup(func() { connectDaemon = daemon.Connect })
	for _, c := range []struct {
		daemon, word string
		fails        bool
	}{{"v0.2.3", "older", true}, {"v0.4.0", "newer", false}, {"v0.3.0", "", false}} {
		d := newDaemonForCLIInfo(t, nil, localapi.Info{Version: c.daemon})
		out, _, err := d.run(t, false, "", "status")
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(out, "the daemon is "+c.word); got != (c.word != "") {
			t.Errorf("daemon %s, status:\n%s", c.daemon, out)
		}
		cm := newCmd(context.Background(), "doctor")
		cm.home = t.TempDir()
		if err := os.Chmod(cm.home, 0o700); err != nil {
			t.Fatal(err)
		}
		cm.cl = d.cl
		var buf bytes.Buffer
		o := harness.Options{HomeDir: t.TempDir(), StateDir: t.TempDir(), Binary: "/opt/a2p2",
			LookPath: func(string) (string, error) { return "", errors.New("not on PATH") }}
		_ = runDoctor(cm, &buf, o)
		line := ""
		for _, l := range strings.Split(buf.String(), "\n") {
			if strings.Contains(l, "daemon version") {
				line += l + "\n"
			}
		}
		switch {
		case c.word == "":
			if line != "" {
				t.Errorf("same version, doctor:\n%s", buf.String())
			}
		case c.fails:
			if !strings.HasPrefix(line, "FAIL") || !strings.Contains(buf.String(), "fix: a2p2 stop") {
				t.Errorf("older daemon, doctor:\n%s", buf.String())
			}
		default:
			if !strings.HasPrefix(line, "warn") {
				t.Errorf("newer daemon, doctor:\n%s", buf.String())
			}
		}
	}
}

// A send to a label not registered yet says the message is held for it
// (D73), never that it was not delivered.
func TestSendSaysAMessageToAnUnregisteredLabelIsHeldForIt(t *testing.T) {
	one := notRegisteredLine([]string{"a@1"})
	if one != "held for a@1 until it first uses a2p2 on this machine (its whoami tool, or a2p2 inbox --as LABEL), then unread for it (while among this machine's newest 10000 messages)" {
		t.Fatalf("one: %q", one)
	}
	if got := notRegisteredLine([]string{"a@1", "b@1", "c@1"}); got != "held for a@1, b@1, c@1 until each first uses a2p2 on this machine (its whoami tool, or a2p2 inbox --as LABEL), then unread for each"+heldWindow {
		t.Fatalf("three: %q", got)
	}
	five := notRegisteredLine([]string{"a@1", "b@1", "c@1", "d@1", "e@1"})
	if !strings.HasPrefix(five, "held for a@1, b@1, c@1 and 2 more until each first uses a2p2") || strings.Contains(five, "d@1") {
		t.Fatalf("five: %q", five)
	}
	if notRegisteredLine(nil) != "" {
		t.Fatal("none must print nothing")
	}
}

func versionOutput(t *testing.T, home string, args ...string) (string, error) {
	t.Helper()
	c := newCmd(t.Context(), "version")
	c.home = home
	var out bytes.Buffer
	err := versionCmd(c, args, &out)
	if *c.json && err == nil {
		var compact bytes.Buffer
		if err := json.Compact(&compact, out.Bytes()); err != nil {
			t.Fatal(err)
		}
		return compact.String(), nil
	}
	return out.String(), err
}

func TestVersionNeverStartsADaemon(t *testing.T) {
	old := version
	version = "v1.2.3"
	t.Cleanup(func() { version = old })
	connectDaemon = func(context.Context, string) (*localapi.Client, error) {
		t.Fatal("version must never use the auto-start path")
		return nil, nil
	}
	t.Cleanup(func() { connectDaemon = daemon.Connect })
	base := "/tmp"
	if runtime.GOOS == "windows" {
		base = os.TempDir()
	}
	dir, err := os.MkdirTemp(base, "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	home := dir + "/missing"
	for _, tc := range []struct {
		args []string
		want string
		code int
	}{
		{nil, "a2p2 v1.2.3\n", 0},
		{[]string{"--json"}, `{"version":"v1.2.3"}`, 0},
		{[]string{"--daemon", "--json"}, "", 1},
		{[]string{"--schema", "--json"}, "", 1},
		{[]string{"--check-schema", "--json"}, `{"version":"v1.2.3"}`, 0},
		{[]string{"--check-schema"}, "a2p2 v1.2.3\nschema absent (no database to migrate)\n", 0},
		{[]string{"--check-schema", "--schema"}, "", 2},
		{[]string{"--daemon", "extra"}, "", 2},
	} {
		out, err := versionOutput(t, home, tc.args...)
		if code := exitCode(err); code != tc.code || out != tc.want {
			t.Errorf("%v: exit %d, %q, %v", tc.args, code, out, err)
		}
	}
	if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected daemon home: %v", err)
	}
	if err := daemon.PrepareHome(home); err != nil {
		t.Fatal(err)
	}
	if out, err := versionOutput(t, home, "--daemon"); out != "" || exitCode(err) != 1 || !strings.Contains(err.Error(), "no daemon listening") {
		t.Fatalf("empty home: %q %v", out, err)
	}
	if out, err := versionOutput(t, home, "--schema"); out != "" || exitCode(err) != 1 {
		t.Fatalf("missing database %q: %v", out, err)
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Fatalf("home changed: %v %v", files, err)
	}
}

func TestVersionComparesRunningDaemon(t *testing.T) {
	d := wholeDaemon(t)
	old := version
	t.Cleanup(func() { version = old })
	st, err := daemon.Client(d.home).BriefStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	features, err := json.Marshal(st.Features)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		cli, match string
		same       bool
	}{
		{"test", "same version", true},
		{"dev", "different versions", false},
	} {
		version = tc.cli
		for _, asJSON := range []bool{false, true} {
			args := []string{"--daemon"}
			want := "a2p2   " + tc.cli + "\ndaemon test (" + tc.match + ")\n"
			if asJSON {
				args = append(args, "--json")
				want = fmt.Sprintf(`{"version":%q,"daemon_version":"test","same_version":%t,"daemon_api_prefix":"/v2/","daemon_features":%s}`, tc.cli, tc.same, features)
			}
			if out, err := versionOutput(t, d.home, args...); err != nil || out != want {
				t.Errorf("%v: got %q, %v; want %q", args, out, err, want)
			}
		}
	}
}

func TestVersionReportsSchemaWithAndWithoutDaemonVersion(t *testing.T) {
	d := wholeDaemon(t)
	out, err := versionOutput(t, d.home, "--schema")
	if err != nil || !strings.Contains(out, "(current, this build supports ") || strings.Contains(out, "daemon") {
		t.Fatalf("schema: %q %v", out, err)
	}
	out, err = versionOutput(t, d.home, "--daemon", "--schema", "--json")
	var r struct {
		Daemon string `json:"daemon_version"`
		Schema struct {
			Version, Oldest, Latest int
			Status                  string
		}
	}
	if err != nil || json.Unmarshal([]byte(out), &r) != nil || r.Daemon != "test" || r.Schema.Version == 0 || r.Schema.Oldest == 0 || r.Schema.Latest != r.Schema.Version || r.Schema.Status != "current" {
		t.Fatalf("combined: %q %v", out, err)
	}
}

func TestVersionExplainsSchemaRangeOffline(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	if err := daemon.PrepareHome(home); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "a2p2.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := store.InspectSchema(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		v      int
		status string
	}{{r.Latest, "current"}, {r.Oldest - 1, "too old"}, {r.Oldest, "migration required"}, {r.Latest + 1, "too new"}} {
		if tc.status == "migration required" && r.Oldest == r.Latest {
			continue
		}
		binary.BigEndian.PutUint32(data[60:64], uint32(tc.v))
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		out, err := versionOutput(t, home, "--schema")
		if err != nil || !strings.Contains(out, fmt.Sprintf("schema %d (%s,", tc.v, tc.status)) {
			t.Fatalf("version %d: %q %v", tc.v, out, err)
		}
		if strings.Contains(out, "back up the entire a2p2 home") != (tc.status == "migration required") {
			t.Fatalf("unexpected backup guidance for %s: %q", tc.status, out)
		}
		checked, err := versionOutput(t, home, "--check-schema")
		if tc.v >= r.Oldest && tc.v <= r.Latest {
			if err != nil || checked != out {
				t.Fatalf("candidate: %q %v", checked, err)
			}
		} else if checked != "" || exitCode(err) != 1 || !strings.Contains(err.Error(), "outside this build") ||
			!strings.Contains(err.Error(), "A2P2_HOME and A2P2_INSTALL_DIR") {
			t.Fatalf("unsupported schema: %q %v", checked, err)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(data, got) {
			t.Fatalf("schema check changed the database: %v", err)
		}
	}
}

func TestVersionCheckSchemaRefusesUnreadableDatabase(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	if err := daemon.PrepareHome(home); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "a2p2.db"), []byte("unknown"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := versionOutput(t, home, "--check-schema", "--json")
	if out != "" || exitCode(err) != 1 || !strings.Contains(err.Error(), "cannot read home schema") {
		t.Fatalf("broken database: %q %v", out, err)
	}
}
