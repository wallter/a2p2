package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func doctorOutput(t *testing.T, mode os.FileMode, onPath ...string) (string, error) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("state directory modes are a Unix rule")
	}
	connectDaemon = func(context.Context, string) (*localapi.Client, error) {
		return nil, errors.New("no daemon in this test")
	}
	t.Cleanup(func() { connectDaemon = daemon.Connect })
	home := t.TempDir()
	if err := os.Chmod(home, mode); err != nil {
		t.Fatal(err)
	}
	c := newCmd(context.Background(), "doctor")
	c.home = home
	o := harness.Options{HomeDir: t.TempDir(), StateDir: t.TempDir(), Binary: "/opt/a2p2",
		LookPath: func(f string) (string, error) {
			for _, n := range onPath {
				if n == f {
					return "/bin/" + f, nil
				}
			}
			return "", errors.New("not on PATH")
		}}
	var out bytes.Buffer
	err := runDoctor(c, &out, o)
	return out.String(), err
}

func TestDoctorOnAFreshMachineSaysHowToConnectAHarness(t *testing.T) {
	want := "No harness is connected. Run: a2p2 install claude (or codex, agy, opencode, hermes, pi), then a2p2 doctor again.\n"

	got, _ := doctorOutput(t, 0o700)
	if !strings.HasSuffix(got, want) || strings.Contains(got, "not connected") {
		t.Fatalf("no harness on the PATH:\n%s", got)
	}

	got, _ = doctorOutput(t, 0o700, "claude")
	if !strings.Contains(got, "not connected (to connect: a2p2 install claude)") || !strings.HasSuffix(got, want) {
		t.Fatalf("a harness not connected:\n%s", got)
	}
}

func TestDoctorHintListsTheHarnessesInstallAccepts(t *testing.T) {
	t.Parallel()
	h := noHarnessHint()
	for _, n := range harness.Names {
		if !strings.Contains(h, n) {
			t.Errorf("the hint %q lacks %s", h, n)
		}
	}
}

func TestDoctorDoesNotPointAtTheLogWhenTheStateDirectoryFailed(t *testing.T) {
	got, err := doctorOutput(t, 0o755)
	if err == nil {
		t.Fatalf("an unsafe state directory must still fail doctor:\n%s", got)
	}
	if !strings.Contains(got, "not checked: fix the state directory first") || strings.Contains(got, "daemon.log") {
		t.Fatalf("daemon line after a state directory failure:\n%s", got)
	}
}

func TestHelpEndsWithTheDocsLine(t *testing.T) {
	t.Parallel()
	if !strings.HasSuffix(usage, "\nDocs and source: https://github.com/wallter/a2p2\n") {
		t.Fatalf("help ends with %q", usage[len(usage)-80:])
	}
}

func TestDoctorGivesARoomSetAsideAFixThatWorks(t *testing.T) {
	t.Parallel()
	local, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	st := localapi.Status{Local: local, Quarantined: []localapi.Quarantined{
		{ID: local, Label: "local", Reason: "stored entry x does not verify"},
		{ID: other, Label: "team", Reason: "replay decided"}}}
	cs := quarantineChecks(st)
	if len(cs) != 2 {
		t.Fatalf("checks: %+v", cs)
	}
	for _, c := range cs {
		if c.OK || c.Fix == "" {
			t.Fatalf("not a failing line with a fix: %+v", c)
		}
	}
	if strings.Contains(cs[0].Fix, "room leave") || !strings.Contains(cs[0].Fix, "cannot be left") {
		t.Fatalf("local room fix: %q", cs[0].Fix)
	}
	if !strings.Contains(cs[1].Fix, "a2p2 room leave "+other) {
		t.Fatalf("other room fix: %q", cs[1].Fix)
	}
}

func TestDoctorOpenFilesWarnsWithoutFailing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		f    localapi.OpenFiles
		warn bool
	}{
		{"comfortable", localapi.OpenFiles{Used: 799, Limit: 1000}, false},
		{"four fifths", localapi.OpenFiles{Used: 800, Limit: 1000}, true},
		{"room for 32", localapi.OpenFiles{Used: 32, Limit: 64}, false},
		{"room for 31", localapi.OpenFiles{Used: 33, Limit: 64}, true},
		{"at limit", localapi.OpenFiles{Limit: 64, Exhausted: "process"}, true},
		{"host limit", localapi.OpenFiles{Limit: 4096, Exhausted: "system"}, true},
		{"zero limit", localapi.OpenFiles{}, true},
		{"limit reduced", localapi.OpenFiles{Used: 100, Limit: 64}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := openFilesCheck(tc.f)
			if !c.OK || strings.HasPrefix(c.Info, "warning: ") != tc.warn || (c.Fix != "") != tc.warn {
				t.Fatalf("unexpected check: %+v", c)
			}
			if tc.f.Exhausted != "" && strings.Contains(c.Info, "0 open") {
				t.Fatalf("invented a count: %s", c.Info)
			}
		})
	}
}

func TestDoctorCountsOnlyOpenWaitsThatOutliveATurn(t *testing.T) {
	t.Parallel()
	var st localapi.Status
	st.Listeners = map[string]node.Listener{}
	for _, x := range []struct{ label, harness, state, kind string }{
		{"watch", "codex", node.ListenerOpen, node.ListenWatch},
		{"once", "codex", node.ListenerOpen, node.ListenWait},
		{"in-turn", "codex", node.ListenerOpen, node.ListenInbox},
		{"over", "codex", node.ListenerEnded, node.ListenWatch},
		{"other", "agy", node.ListenerOpen, node.ListenWait},
	} {
		a := store.Agent{ID: x.label + "@m", Label: x.label, Harness: x.harness}
		st.Agents = append(st.Agents, a)
		st.Listeners[a.ID] = node.Listener{State: x.state, Kind: x.kind}
	}
	want := map[string][]string{"codex": {"once", "watch"}, "agy": {"other"}}
	if got := openWaits(st); !reflect.DeepEqual(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
}
