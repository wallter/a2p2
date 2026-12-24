//go:build unix

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/surfacetest"
)

const (
	oldBuild = "v1.0.0"
	newBuild = "v1.1.0" // with another number of the local API
	fixBuild = "v1.0.1" // with the same one
)

// builds are real programs of three versions.
var builds = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp(os.Getenv("A2P2_HOME"), "builds") // TestMain removes it
	if err != nil {
		return "", err
	}
	source, err := filepath.Abs("../../internal/localapi/version.go")
	if err != nil {
		return dir, err
	}
	b, err := os.ReadFile(source)
	if err != nil {
		return dir, err
	}
	changed := strings.NewReplacer("API    = 3", "API    = 99", `"/v3/"`, `"/v99/"`).Replace(string(b))
	if strings.Count(changed, "99") != strings.Count(string(b), "99")+2 {
		return dir, fmt.Errorf("version.go no longer has the lines this test changes")
	}
	other, overlay := filepath.Join(dir, "version.go"), filepath.Join(dir, "overlay.json")
	files, _ := json.Marshal(map[string]map[string]string{"Replace": {source: other}})
	if err := os.WriteFile(other, []byte(changed), 0o600); err != nil {
		return dir, err
	}
	if err := os.WriteFile(overlay, files, 0o600); err != nil {
		return dir, err
	}
	for _, args := range [][]string{{oldBuild}, {fixBuild}, {newBuild, "-overlay", overlay}} {
		build := append([]string{"build", "-ldflags", "-X main.version=" + args[0], "-o", filepath.Join(dir, args[0])}, args[1:]...)
		if out, err := exec.Command("go", append(build, ".")...).CombinedOutput(); err != nil {
			return dir, fmt.Errorf("%w: %s", err, out)
		}
	}
	return dir, nil
})

// openSession is a harness with one MCP server, and the a2p2 installed there.
type openSession struct {
	t       *testing.T
	home    string
	command string
	server  *exec.Cmd
	in      io.Writer
	answers chan string
	id      int
}

func openMCP(t *testing.T) *openSession {
	t.Helper()
	if testing.Short() {
		t.Skip("builds programs")
	}
	dir, err := builds()
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.MkdirTemp(dir, "bin")
	if err != nil {
		t.Fatal(err)
	}
	home := surfacetest.TempDir(t, "a2p2")
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"name":"m","ui":"127.0.0.1:0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	s := &openSession{t: t, home: home, command: filepath.Join(bin, "a2p2"), answers: make(chan string, 100)}
	s.install(oldBuild)
	t.Cleanup(func() { s.run("stop") })
	s.server = s.cmd("mcp", "--harness", "test")
	in, _ := s.server.StdinPipe()
	out, _ := s.server.StdoutPipe()
	s.in, s.server.Stderr = in, t.Output()
	if err := s.server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); _ = s.server.Wait() })
	go func() {
		defer close(s.answers)
		r := bufio.NewReader(out)
		for {
			l, err := r.ReadString('\n')
			if err != nil {
				return
			}
			s.answers <- l
		}
	}()
	s.write(`{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`)
	s.next()
	s.write(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return s
}

func (s *openSession) cmd(args ...string) *exec.Cmd {
	c := exec.Command(s.command, args...)
	c.Env = append(os.Environ(), "A2P2_HOME="+s.home, "A2P2_NAME=")
	return c
}

func (s *openSession) run(args ...string) string {
	s.t.Helper()
	out, err := s.cmd(args...).CombinedOutput()
	if err != nil {
		s.t.Errorf("a2p2 %v: %v %s", args, err, out)
	}
	return string(out)
}

// install puts a build where the command is, as the installers do.
func (s *openSession) install(build string) {
	s.t.Helper()
	dir, _ := builds()
	// A link, since a file just written can be busy in a child another test forks.
	err := os.Link(filepath.Join(dir, build), s.command+".new")
	if err == nil {
		err = os.Rename(s.command+".new", s.command)
	}
	if err != nil {
		s.t.Fatal(err)
	}
}

// upgrade also changes the running daemon.
func (s *openSession) upgrade(build string) {
	s.t.Helper()
	s.install(build)
	s.run("stop")
	s.run("status", "--fingerprint")
}

func (s *openSession) write(lines ...string) {
	s.t.Helper()
	if _, err := io.WriteString(s.in, strings.Join(lines, "\n")+"\n"); err != nil {
		s.t.Fatal(err)
	}
}

func (s *openSession) next() string {
	s.t.Helper()
	select {
	case l, ok := <-s.answers:
		if !ok {
			s.t.Fatal("the server ended")
		}
		return l
	case <-time.After(30 * time.Second):
		s.t.Fatal("no answer")
	}
	return ""
}

// call is one tools/call and the ID its answer has.
func (s *openSession) call(tool, args string) (line, id string) {
	s.id++
	id = strconv.Itoa(s.id)
	return `{"jsonrpc":"2.0","id":` + id + `,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + args + `}}`, id
}

// text is what a tool answered, by the ID of the call.
func (s *openSession) text(l string) (id, text string) {
	s.t.Helper()
	var m struct {
		ID     json.Number `json:"id"`
		Result struct {
			IsError bool
			Content []struct{ Text string }
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(l), &m); err != nil || len(m.Result.Content) == 0 || m.Result.IsError {
		s.t.Fatalf("not a good answer: %v %s", err, l)
	}
	return m.ID.String(), m.Result.Content[0].Text
}

func (s *openSession) ask(tool, args string) string {
	s.t.Helper()
	line, want := s.call(tool, args)
	s.write(line)
	id, text := s.text(s.next())
	if id != want {
		s.t.Fatalf("answer %s for %s", id, want)
	}
	return text
}

// runs is the build the server's process is now.
func (s *openSession) runs() string {
	s.t.Helper()
	var who struct {
		Versions json.RawMessage `json:"different_versions"`
	}
	text := s.ask("whoami", "{}")
	if err := json.Unmarshal([]byte(text), &who); err != nil || who.Versions != nil || !strings.Contains(text, "keeper") {
		s.t.Fatalf("%v %s", err, text)
	}
	return text
}

// A2P2_TEST_UPGRADES sets how often the program is replaced under one session.
func TestAnOpenMCPSessionGoesOnThroughUpgradesAndLosesNoRequest(t *testing.T) {
	t.Parallel()
	s := openMCP(t)
	s.ask("whoami", `{"name":"keeper"}`)
	upgrades := 4
	if n, _ := strconv.Atoi(os.Getenv("A2P2_TEST_UPGRADES")); n > 0 {
		upgrades = n
	}
	for i := range upgrades {
		mail := fmt.Sprintf("mail %d", i)
		s.run("send", "--as", "writer", "--to", "keeper", mail)
		s.upgrade([]string{newBuild, oldBuild}[i%2])
		first, a := s.call("inbox", "{}")
		second, b := s.call("send", fmt.Sprintf(`{"text":"sent %d"}`, i))
		third, c := s.call("peers", "{}")
		if _, err := io.WriteString(s.in, first+"\n"+second+"\n"+third[:20]); err != nil { // the swap cuts the last one
			t.Fatal(err)
		}
		time.Sleep(time.Duration(i%5) * 10 * time.Millisecond)
		s.write(third[20:])
		got := map[string]string{}
		for range 3 {
			id, text := s.text(s.next())
			got[id] = text
		}
		if !strings.Contains(got[a], mail) || !strings.Contains(got[b], `"id"`) || got[c] == "" {
			t.Fatalf("upgrade %d: %v", i, got)
		}
		s.runs()
	}
	history := s.run("history", "--person", "--limit", "500")
	for i := range upgrades {
		if n := strings.Count(history+"\n", fmt.Sprintf("sent %d\n", i)); n != 1 {
			t.Errorf("message %d was sent %d times\n%s", i, n, history)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(s.home, ".mcp-*")); len(left) > 0 {
		t.Errorf("handover files stay: %v", left)
	}
}

func TestAWaitInAnOpenMCPSessionGoesOnThroughAnUpgrade(t *testing.T) {
	t.Parallel()
	s := openMCP(t)
	s.ask("whoami", `{"name":"keeper"}`)
	line, _ := s.call("inbox", `{"wait_seconds":25}`)
	s.write(line)
	time.Sleep(300 * time.Millisecond)
	s.upgrade(newBuild)
	s.run("send", "--as", "writer", "--to", "keeper", "after the upgrade")
	if _, text := s.text(s.next()); !strings.Contains(text, "after the upgrade") {
		t.Fatal(text)
	}
	s.runs()
}

func TestAToolCallAfterAnUpgradeStartsTheNewDaemonAndGoesOverToIt(t *testing.T) {
	t.Parallel()
	s := openMCP(t)
	s.ask("whoami", `{"name":"keeper"}`)
	s.install(newBuild)
	s.run("stop")
	s.runs()
	if out := s.run("version", "--daemon"); !strings.Contains(out, "same version") {
		t.Fatal(out)
	}
}

func TestAnMCPSessionDoesNotGoOverToAProgramThatCannotTakeIt(t *testing.T) {
	t.Parallel()
	s := openMCP(t)
	s.ask("whoami", `{"name":"keeper"}`)
	s.upgrade(newBuild)
	if err := os.Rename(s.command, s.command+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.command, []byte("#!/bin/sh\necho '{\"version\":\""+newBuild+"\"}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	line, _ := s.call("whoami", "{}")
	s.write(line)
	if l := s.next(); !strings.Contains(l, "version_mismatch") || !strings.Contains(l, "start it again") {
		t.Fatal(l)
	}
	if err := os.Rename(s.command+".real", s.command); err != nil {
		t.Fatal(err)
	}
	s.runs() // once the installed one can
}

func TestAnMCPServerGoesOverToANewVersionThatStillUnderstandsIt(t *testing.T) {
	t.Parallel()
	s := openMCP(t)
	s.ask("whoami", `{"name":"keeper"}`)
	s.upgrade(fixBuild)
	s.runs()
}
