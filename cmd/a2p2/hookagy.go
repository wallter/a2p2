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
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/harness"
)

const (
	agyDial    = 2 * time.Second
	agyLockFor = 2 * time.Second
)

var agyID = regexp.MustCompile(`^[0-9A-Za-z-]{1,64}$`) // it becomes a file name

// agyMarker is the file that holds the process ID of a conversation's waiter.
// The newest waiter writes it, and one that finds another's ID there ends.
func agyMarker(home, conversation string) string {
	return filepath.Join(home, "agy-wake", conversation)
}

// agyMark changes markers under one lock, so that none is removed that another
// process has just written.
func agyMark(home string, change func()) error {
	dir := filepath.Join(home, "agy-wake")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return daemon.WithLock(dir, ".lock", agyLockFor, change)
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
		if _, err := os.Stat(marker); err == nil && call.Canceled {
			_ = agyMark(c.home, func() { _ = os.Remove(marker) })
		}
		return
	}
	// A turn's start replaces the waiter, whose address and token may be old. A
	// later call starts one if none is there: the agent may have used a2p2 since.
	if _, err := os.Stat(marker); !agyRoot(os.Getenv, call.Conversation) || !call.TurnStart && err == nil {
		return
	}
	mode := harness.SessionMode("agy", harness.Options{})
	if !harness.Wakes("agy", wake, mode) {
		return
	}
	self, err := os.Executable()
	if err != nil {
		return
	}
	b, _ := json.Marshal(map[string]any{"conversationId": call.Conversation, "workspacePaths": call.Workspaces, "permission_mode": mode})
	_ = startAgyWaiter(self, b)
}

// startAgyWaiter writes the input only once the waiter runs and can read it: a
// pipe holds little.
func startAgyWaiter(program string, input []byte) error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer w.Close()
	waiter := exec.Command(program, "hook", "--harness", "agy", "--event", harness.WakeEvent)
	waiter.Stdin = r
	_, err = daemon.StartDetached(waiter)
	_ = r.Close()
	if err == nil {
		_, err = w.Write(input)
	}
	return err
}

// agyWaits makes this process the conversation's waiter until another is, the
// person stops the agent, or agy is gone.
func agyWaits(ctx context.Context, end func(), home, conversation, address string, every time.Duration) (release func(), ok bool) {
	marker := agyMarker(home, conversation)
	if !agyRoot(os.Getenv, conversation) {
		return nil, false
	}
	if agyMark(home, func() { _ = os.WriteFile(marker, []byte(strconv.Itoa(os.Getpid())), 0o600) }) != nil || !agyCurrent(home, conversation) {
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
		_ = agyMark(home, func() {
			if agyCurrent(home, conversation) {
				_ = os.Remove(marker)
			}
		})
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
