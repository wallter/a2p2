package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestStatusAgentShowsWaitAndUnreadWithoutActingAsTheAgent(t *testing.T) {
	var identities, statuses atomic.Int32
	d := newDaemonForCLIWith(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v2/identity":
				identities.Add(1)
			case "/v2/status":
				statuses.Add(1)
			default:
				t.Errorf("unexpected call %s", r.URL.Path)
			}
			next.ServeHTTP(w, r)
		})
	})
	a, err := d.s.Register(t.Context(), "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	d.mailBob(t, "alice", "private message")
	sender, err := d.s.Register(t.Context(), "test", "carol", "/w/carol")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Send(t.Context(), node.SendInput{Agent: sender.ID, Room: "team", Text: "private message", To: []string{a.ID}}); err != nil {
		t.Fatal(err)
	}

	if _, err := d.s.Inbox(t.Context(), a.ID, "team", node.InboxOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Levels(t.Context(), a.ID, "team", "none"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = d.s.Inbox(ctx, a.ID, "local", node.InboxOpts{Mark: true, First: []string{"important"}, Wait: time.Minute})
	}()
	d.untilListening(t, "bob")
	out, _, err := d.run(t, false, "", "status", "--agent", "bob")
	if err != nil || !strings.Contains(out, a.ID) || !strings.Contains(out, "local") || !strings.Contains(out, "1 unread") || !strings.Contains(out, "filtered (check --from and --first)") ||
		!strings.Contains(out, "team") || !strings.Contains(out, "1 unread  no a2p2 wait shown (check --room)") || strings.Contains(out, "private message") || strings.Contains(out, "important") {
		t.Fatalf("status: %q, %v", out, err)
	}
	active, _, err := d.run(t, false, "", "status", "--json", "--agent=bob")
	var open node.AgentIdentity
	if err != nil || json.Unmarshal([]byte(active), &open) != nil || !open.Listening ||
		len(open.Rooms) != 2 || open.Rooms[0].Wait != "filtered" || open.Rooms[0].Unread != 1 ||
		open.Rooms[1].Unread != 1 || open.Rooms[1].Wait != "" ||
		strings.Contains(active, "--room") || strings.Contains(active, "--first") || strings.Contains(active, "important") || strings.Contains(active, "private message") {
		t.Fatalf("active json: %q, %v", active, err)
	}
	cancel()
	<-done
	raw, _, err := d.run(t, false, "", "status", "--json", "--agent=bob")
	var got node.AgentIdentity
	if err != nil || json.Unmarshal([]byte(raw), &got) != nil || got.Listening || len(got.Rooms) != 2 || got.Rooms[0].Unread != 1 || got.Rooms[0].Wait != "" || got.Rooms[0].Level != "addressed" || strings.Contains(raw, "private message") || !strings.Contains(raw, a.ID) || identities.Load() != 3 {
		t.Fatalf("json: %q, calls %d, %v", raw, identities.Load(), err)
	}
	for _, args := range [][]string{{"--agent", "missing"}, {"--agent", "missing", "--listening"}} {
		out, _, err := d.run(t, false, "", "status", args...)
		if err == nil || localapi.RefusalOf(err).Code != node.ErrorNotRegistered || out != "" ||
			!strings.Contains(err.Error(), "whoami") || strings.Contains(err.Error(), "call register") {
			t.Fatalf("unknown label %v: %q, %v", args, out, err)
		}
	}
	if identities.Load() != 4 || statuses.Load() != 1 {
		t.Fatalf("expected one call per lookup, got %d identity and %d status", identities.Load(), statuses.Load())
	}
	agents, err := d.s.Agents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, agent := range agents {
		if agent.Label == "missing" {
			t.Fatal("lookup created an agent")
		}
	}
}

func TestStatusAgentNamesDifferentBuilds(t *testing.T) {
	for _, build := range []string{"", version, "other-build"} {
		d := newDaemonForCLIInfo(t, nil, localapi.Info{Version: build})
		if _, err := d.s.Register(t.Context(), "test", "bob", "/w/bob"); err != nil {
			t.Fatal(err)
		}
		out, _, err := d.run(t, false, "", "status", "--agent", "bob")
		want := build != "" && build != version
		if err != nil || strings.Contains(out, "builds   ") != want ||
			want && !strings.Contains(out, "daemon "+build+", CLI "+version) {
			t.Errorf("daemon %q: %q, %v", build, out, err)
		}
	}
}

func TestStatusAgentDoesNotInferRoomFromPlainInboxWait(t *testing.T) {
	d := newDaemonForCLI(t)
	a, err := d.s.Register(t.Context(), "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	d.mailBob(t, "alice", "local mail")
	closed, _, err := d.run(t, false, "", "status", "--agent", "bob")
	if err != nil || strings.Count(closed, "no open a2p2 wait") != 2 || strings.Contains(closed, "wait scope unknown") {
		t.Fatalf("closed: %q, %v", closed, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = d.s.Inbox(ctx, a.ID, "team", node.InboxOpts{Wait: time.Minute})
	}()
	defer func() { cancel(); <-done }()
	d.untilListening(t, "bob")
	out, _, err := d.run(t, false, "", "status", "--agent", "bob")
	if err != nil || !strings.Contains(out, "1 unread") || !strings.Contains(out, "An inbox wait is open") ||
		strings.Count(out, "wait scope unknown") != 2 || strings.Contains(out, "no open") || strings.Contains(out, "--room") {
		t.Fatalf("plain wait: %q, %v", out, err)
	}
}

func TestStatusAgentExplainsQuietWaitAtNone(t *testing.T) {
	d := newDaemonForCLI(t)
	a, err := d.s.Register(t.Context(), "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Levels(t.Context(), a.ID, "local", "none"); err != nil {
		t.Fatal(err)
	}
	d.mailBob(t, "alice", "private message")
	if out, _, err := d.run(t, false, "", "status", "--agent", "bob"); err != nil ||
		!strings.Contains(out, "no open a2p2 wait (new messages go to skipped)") || strings.Contains(out, "private message") {
		t.Fatalf("before wait at none: %q, %v", out, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = d.s.Inbox(ctx, a.ID, "", node.InboxOpts{Mark: true, Wait: time.Minute})
	}()
	defer func() { cancel(); <-done }()
	d.untilListening(t, "bob")
	out, _, err := d.run(t, false, "", "status", "--agent", "bob")
	if err != nil || strings.Count(out, "unfiltered (new messages go to skipped)") != 1 ||
		strings.Contains(out, "private message") || strings.Contains(out, "check --") {
		t.Fatalf("wait at none: %q, %v", out, err)
	}
}

func TestStatusAgentAcceptsTheDisplayedIDOnlyOnTheMatchingMachine(t *testing.T) {
	d := newDaemonForCLI(t)
	a, err := d.s.Register(t.Context(), "test", "reader", "/w/reader")
	if err != nil {
		t.Fatal(err)
	}
	wrong := a.ID[:len(a.ID)-1] + "0"
	if wrong == a.ID {
		wrong = a.ID[:len(a.ID)-1] + "1"
	}
	for _, flags := range [][]string{nil, {"--json"}, {"--listening"}, {"--listening", "--json"}} {
		check := func(target string) (string, error) {
			out, _, err := d.run(t, false, "", "status", append([]string{"--agent", target}, flags...)...)
			return out, err
		}
		want, err := check("reader")
		if err != nil || !strings.Contains(want, a.ID) {
			t.Fatalf("label %v: %q %v", flags, want, err)
		}
		if out, err := check(a.ID); err != nil || out != want {
			t.Fatalf("displayed ID %v: %q %v", flags, out, err)
		}
		for _, other := range []string{wrong, a.ID + strings.Repeat("a", 56)} {
			if out, err := check(other); out != "" || exitCode(err) != 2 || localapi.RefusalOf(err).Code != node.ErrorNotRegistered {
				t.Fatalf("different ID %v: %q %v", flags, out, err)
			}
		}
	}
}

func TestStatusAgentRefusesASharedShortID(t *testing.T) {
	machine := strings.Repeat("a", 64)
	full := "bob@" + machine
	var legacy atomic.Bool
	d := newDaemonForCLIWith(t, func(_ http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v2/identity":
				w.Write([]byte(`{"agent":"` + full + `","id_shared":true}`))
			case "/v2/status":
				if legacy.Load() {
					w.Write([]byte(`{"node":"` + machine + `","id_shared":true,"features":["inbox_filters"],"agents":[{"id":"bob@aaaaaaaa","label":"bob"}]}`))
					return
				}
				w.Write([]byte(`{"agents":[{"id":"` + full + `","label":"bob"}]}`))
			default:
				t.Errorf("unexpected request: %s", r.URL.Path)
				w.WriteHeader(http.StatusBadRequest)
			}
		})
	})
	for i, flags := range [][]string{nil, {"--listening"}, {"--listening"}} {
		legacy.Store(i == 2)
		for _, target := range []string{full, "bob@aaaaaaaa"} {
			args := append([]string{"--json", "--agent", target}, flags...)
			out, _, err := d.run(t, false, "", "status", args...)
			if target == full {
				if err != nil || !strings.Contains(out, full) {
					t.Fatalf("full ID: %q %v", out, err)
				}
			} else if out != "" || exitCode(err) != 2 || localapi.RefusalOf(err).Code != node.ErrorNotRegistered {
				t.Fatalf("shared short ID: %q %v", out, err)
			}
		}
	}
}

func TestStatusAgentRejectsAmbiguousLookups(t *testing.T) {
	d := newDaemonForCLI(t)
	for _, args := range [][]string{{"--listening"}, {"--agent", "bob", "--listening", "--fingerprint"}, {"--agent="}, {"--agent", "bad label"}, {"--agent", "bob@"}, {"--agent", "bob@1234567"}, {"--agent", "bob@bad-name"}, {"--agent", "bob@ABCDEF12"}, {"--agent", "bob", "--agent", "alice"}, {"--agent", "bob", "--fingerprint"}, {"--agent", "bob", "--as", "alice"}, {"--agent", "bob", "--person"}} {
		if _, _, err := d.run(t, false, "", "status", args...); !errors.Is(err, errUsage) {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestStatusAgentRecognizesOlderDaemonsWithoutHidingOtherRefusals(t *testing.T) {
	for _, tc := range []struct {
		name          string
		status        int
		message, want string
	}{
		{"missing route", 404, "unknown route", node.ErrorVersion},
		{"only agent IDs", 400, `"" is not an agent on this machine`, node.ErrorVersion},
		{"different refusal", 400, "cannot inspect this room", node.ErrorInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDaemonForCLIWith(t, func(_ http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != "/v2/identity" {
						t.Errorf("unexpected request %s", r.URL.Path)
					}
					w.WriteHeader(tc.status)
					_ = json.NewEncoder(w).Encode(localapi.Refusal{Code: node.ErrorInvalid, Error: tc.message})
				})
			})
			out, _, err := d.run(t, false, "", "status", "--agent", "bob")
			if err == nil || out != "" || localapi.RefusalOf(err).Code != tc.want {
				t.Fatalf("output %q, error %v", out, err)
			}
		})
	}
}

func TestListeningCheckSelectsOnlyTheRequestedAgent(t *testing.T) {
	for _, tc := range []struct{ name, reply, want, code string }{
		{"open", `{"agents":[{"id":"bob@12345678","label":"bob","listening":true}]}`, `{"agent":"bob@12345678","listening":true}`, ""},
		{"closed", `{"agents":[{"id":"bob@12345678","label":"bob"}]}`, `{"agent":"bob@12345678","listening":false}`, ""},
		{"older full status", `{"node":"legacy","features":["inbox_filters"],"agents":[{"label":"bobby","id":"other"},{"label":"bob","id":"bob@12345678","cwd":"/private","listening":true}]}`, `{"agent":"bob@12345678","listening":true}`, ""},
		{"empty legacy registry", `{"node":"legacy","features":["inbox_filters"],"agents":null}`, "", node.ErrorNotRegistered},
		{"too old", `{"node":"legacy","agents":[{"label":"bob","id":"bob@12345678"}]}`, "", node.ErrorVersion},
		{"missing ID", `{"agents":[{"label":"bob"}]}`, "", node.ErrorUnavailable},
		{"incomplete", `{"agents":[],"agents_omitted":5}`, "", node.ErrorVersion},
		{"missing", `{"agents":[]}`, "", node.ErrorNotRegistered},
		{"prefix", `{"node":"legacy","features":["inbox_filters"],"agents":[{"label":"bobby","id":"other"}]}`, "", node.ErrorNotRegistered},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			d := newDaemonForCLIWith(t, func(_ http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					var req localapi.StatusReq
					if r.URL.Path != "/v2/status" || json.NewDecoder(r.Body).Decode(&req) != nil || req != (localapi.StatusReq{LocalAgent: "bob"}) {
						t.Errorf("unexpected %s %+v", r.URL.Path, req)
					}
					_, _ = w.Write([]byte(tc.reply))
				})
			})
			out, _, err := d.run(t, false, "", "status", "--agent", "bob", "--listening", "--json")
			if calls.Load() != 1 || (err == nil) != (tc.code == "") || err != nil && localapi.RefusalOf(err).Code != tc.code || strings.Join(strings.Fields(out), "") != tc.want {
				t.Fatalf("output %q, calls %d, err %v", out, calls.Load(), err)
			}
			if tc.code == "" {
				want := "bob@12345678  inbox wait open\n"
				if tc.name == "closed" {
					want = "bob@12345678  no open inbox wait\n"
				}
				if got, _, err := d.run(t, false, "", "status", "--agent", "bob", "--listening"); err != nil || got != want || calls.Load() != 2 {
					t.Fatalf("plain text %q, calls %d, err %v", got, calls.Load(), err)
				}
			}
		})
	}
}

func TestAgentStatusNeverStartsADaemon(t *testing.T) {
	old := connectDaemon
	t.Cleanup(func() { connectDaemon = old })
	connectDaemon = func(context.Context, string) (*localapi.Client, error) {
		t.Fatal("unexpected startup")
		return nil, nil
	}
	base := "/tmp"
	if runtime.GOOS == "windows" {
		base = os.TempDir()
	}
	dir, err := os.MkdirTemp(base, "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	home := filepath.Join(dir, "absent")
	d := &daemonForCLI{home: home}
	check := func() {
		t.Helper()
		for _, flags := range [][]string{nil, {"--listening"}, {"--json"}, {"--listening", "--json"}} {
			out, _, err := d.run(t, false, "", "status", append([]string{"--agent", "reader"}, flags...)...)
			if out != "" || exitCode(err) != 1 || !strings.Contains(err.Error(), "did not start") {
				t.Fatalf("flags %v: %q, %v", flags, out, err)
			}
		}
	}
	check()
	if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("home changed: %v", err)
	}
	if err := daemon.PrepareHome(home); err != nil {
		t.Fatal(err)
	}
	check()
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Fatalf("home changed: %v %v", files, err)
	}
}

type refusedStatusOutput struct{}

func (refusedStatusOutput) Write([]byte) (int, error) { return 0, syscall.ECONNREFUSED }

func TestAgentStatusPreservesOutputErrors(t *testing.T) {
	d := newDaemonForCLI(t)
	if _, err := d.s.Register(t.Context(), "test", "bob", "/w/bob"); err != nil {
		t.Fatal(err)
	}
	for _, asJSON := range []bool{false, true} {
		c := newCmd(t.Context(), "status")
		c.cl = d.cl
		*c.json = asJSON
		if err := agentStatus(c, mailboxTarget{label: "bob"}, refusedStatusOutput{}); !errors.Is(err, syscall.ECONNREFUSED) {
			t.Errorf("json=%t: wanted output error, got %v", asJSON, err)
		}
	}
}

func TestStatusAgentShowsWhenTheAgentWasLastActiveAndHowOldItsOldestUnreadIs(t *testing.T) {
	d := newDaemonForCLI(t)
	bob, err := d.s.Register(t.Context(), "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	d.mailBob(t, "alice", "first private message")
	d.mailBob(t, "carol", "second private message")

	out, _, err := d.run(t, false, "", "status", "--agent", "bob")
	if err != nil || !strings.Contains(out, "active   "+clock(localapi.Time(bob.LastActive))) {
		t.Fatalf("no active line: %q, %v", out, err)
	}
	if strings.Count(out, "oldest ") != 1 || !strings.Contains(out, "2 unread  no open a2p2 wait  oldest ") {
		t.Fatalf("output: %q, %v", out, err)
	}

	raw, _, err := d.run(t, false, "", "status", "--json", "--agent=bob")
	var got node.AgentIdentity
	if err != nil || json.Unmarshal([]byte(raw), &got) != nil {
		t.Fatalf("json: %q, %v", raw, err)
	}
	if got.LastActive != localapi.Time(bob.LastActive) {
		t.Fatalf("last active %q, want %v", got.LastActive, bob.LastActive)
	}
	if len(got.Rooms) != 2 {
		t.Fatalf("rooms %+v", got.Rooms)
	}
	for _, r := range got.Rooms {
		if r.Label == "local" {
			if r.Unread != 2 || r.OldestUnread == "" {
				t.Errorf("local room %+v", r)
			}
		} else if r.Unread != 0 || r.OldestUnread != "" {
			t.Errorf("quiet room %+v", r)
		}
	}
}

func TestCompactAgeFormatsDurations(t *testing.T) {
	now := time.Now()
	future := now.Add(time.Hour).Format(time.RFC3339)
	for _, c := range []struct {
		at   string
		want string
	}{{now.Add(-time.Second).Format(time.RFC3339), "<1m"}, {now.Add(-90 * time.Second).Format(time.RFC3339), "1m"},
		{now.Add(-2 * time.Hour).Format(time.RFC3339), "2h"}, {now.Add(-26 * time.Hour).Format(time.RFC3339), "1d"},
		{future, clock(future) + " (clock ahead)"}} {

		if got := compactAge(c.at); got != c.want {
			t.Errorf("%v: %q, want %q", c.at, got, c.want)
		}
	}
	if got := compactAge("not a time"); got != "" {
		t.Errorf("unparseable: %q", got)
	}
}
