// The wake in Antigravity (agy). Its hooks block, so the hook of a turn's start
// leaves one waiter behind for each conversation, a process of its own, which
// gives the wake sentence to agy agentapi send-message.
//
// ANTIGRAVITY_CSRF_TOKEN is a credential of the session. It stays in the
// environment that the waiter inherits: a2p2 only looks whether it is there.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/harness"
)

const (
	agyTakeover = 3 * parentEvery // how long a new waiter lets the one before it end
	agyParents  = 4               // processes above the hook that are looked at
	agyDial     = 2 * time.Second
)

var agyID = regexp.MustCompile(`^[0-9A-Za-z-]{1,64}$`) // it becomes a file name

// agyMarker is the file that holds the process ID of a conversation's waiter.
// The newest waiter writes it, and one that finds another's ID there ends.
func agyMarker(home, conversation string) string {
	return filepath.Join(home, "agy-wake", conversation)
}

func agyCurrent(home, conversation string) bool {
	b, err := os.ReadFile(agyMarker(home, conversation))
	return err == nil && string(b) == strconv.Itoa(os.Getpid())
}

// agyRoot reports whether the environment is that of a conversation that mail
// can wake: not a sub-agent's, which has its own ID and the root's.
func agyRoot(getenv func(string) string, conversation string) bool {
	root := getenv("ANTIGRAVITY_ROOT_CONVERSATION_ID")
	return agyID.MatchString(conversation) && getenv("ANTIGRAVITY_CONVERSATION_ID") == conversation && (root == "" || root == conversation) &&
		getenv("ANTIGRAVITY_LS_ADDRESS") != "" && getenv("ANTIGRAVITY_CSRF_TOKEN") != ""
}

// agyHook does what the two agy hooks do besides the notice: one at a model
// call starts a waiter, and one at the end of a turn that the person stopped
// ends it, so that mail starts nothing until the person types.
func (c *cmd) agyHook(event string, wake daemon.Wake, in []byte) {
	call := harness.ReadAgyCall(in)
	if !agyID.MatchString(call.Conversation) {
		return
	}
	marker := agyMarker(c.home, call.Conversation)
	if event == harness.StoppedEvent {
		if call.Canceled {
			_ = os.Remove(marker)
		}
		return
	}
	// A turn's start replaces the waiter, whose address and token may be old. A
	// later call starts one if none is there: the agent may have used a2p2 since.
	if _, err := os.Stat(marker); !agyRoot(os.Getenv, call.Conversation) || !call.TurnStart && err == nil {
		return
	}
	mode := agyMode(os.Getppid(), processLine)
	if !harness.Wakes("agy", wake, mode) {
		return
	}
	self, err := os.Executable()
	if err != nil {
		return
	}
	r, w, err := os.Pipe()
	if err != nil {
		return
	}
	defer r.Close()
	b, _ := json.Marshal(map[string]any{"conversationId": call.Conversation, "workspacePaths": call.Workspaces, "permission_mode": mode})
	_, _ = w.Write(b) // small enough for the pipe to hold
	_ = w.Close()
	waiter := exec.Command(self, "hook", "--harness", "agy", "--event", harness.WakeEvent)
	waiter.Stdin = r
	_, _ = daemon.StartDetached(waiter)
}

// agyMode looks for the flag that makes agy ask for no permission: its hooks
// are not told. An approval in agy's settings is not seen.
func agyMode(pid int, line func(int) (parent int, args string)) string {
	for range agyParents {
		parent, args := line(pid)
		if strings.Contains(args, "--dangerously-skip-permissions") {
			return "bypassPermissions"
		}
		if pid = parent; pid <= 1 {
			break
		}
	}
	return "default"
}

func processLine(pid int) (parent int, args string) {
	out, _ := exec.Command("ps", "-o", "ppid=,args=", "-p", strconv.Itoa(pid)).Output()
	first, args, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	parent, _ = strconv.Atoi(first)
	return parent, args
}

// agyWaits makes this process the conversation's waiter until another is, the
// person stops the agent, or agy is gone.
func agyWaits(ctx context.Context, end func(), home, conversation, address string, every time.Duration) (release func(), ok bool) {
	marker := agyMarker(home, conversation)
	if !agyRoot(os.Getenv, conversation) || os.MkdirAll(filepath.Dir(marker), 0o700) != nil ||
		os.WriteFile(marker, []byte(strconv.Itoa(os.Getpid())), 0o600) != nil {
		return nil, false
	}
	go func() {
		defer end()
		tick := time.NewTicker(every)
		defer tick.Stop()
		for agyCurrent(home, conversation) && agyThere(address) {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return func() {
		if agyCurrent(home, conversation) {
			_ = os.Remove(marker)
		}
	}, true
}

// agyThere reports whether something still listens where agy did. A computer
// that is too busy to answer counts as yes.
func agyThere(address string) bool {
	conn, err := net.DialTimeout("tcp", address, agyDial)
	if err == nil {
		_ = conn.Close()
		return true
	}
	var slow net.Error
	return errors.As(err, &slow) && slow.Timeout()
}
