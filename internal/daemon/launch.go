package daemon

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/wallter/a2p2/internal/store"
)

// What a daemon that could not start exits with. The command that started it
// reads its reason from this, and any other from the log.
const (
	exitOldSchema     = 4
	exitNewSchema     = 5
	exitNoUpgradeCopy = 6
	exitOtherDaemon   = 7
)

// lastLineMax is how much of the end of the log is read for a daemon's last line.
const lastLineMax = 4 << 10

// ExitCode is the exit code of a daemon that ended with err, 0 if it has none
// of its own.
func ExitCode(err error) int {
	switch {
	case errors.Is(err, store.ErrOldSchema):
		return exitOldSchema
	case errors.Is(err, store.ErrNewSchema):
		return exitNewSchema
	case errors.Is(err, store.ErrNoUpgradeCopy):
		return exitNoUpgradeCopy
	case errors.Is(err, errOtherDaemon):
		return exitOtherDaemon
	}
	return 0
}

// launch starts a daemon that outlives this process. What it sends says why the
// daemon ended, unless another one had won the start: that one may yet answer.
func launch(cmd *exec.Cmd, home string) (<-chan error, error) {
	logf, err := os.OpenFile(logPath(home), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer logf.Close()
	var from int64
	if st, err := logf.Stat(); err == nil {
		from = st.Size()
	}
	cmd.Stdout, cmd.Stderr = logf, logf
	if cmd, err = startDetached(cmd); err != nil {
		return nil, fmt.Errorf("start daemon: %w", err)
	}
	refused := make(chan error, 1)
	go func() {
		_ = cmd.Wait()
		switch code := cmd.ProcessState.ExitCode(); code {
		case exitOldSchema:
			refused <- store.ErrOldSchema
		case exitNewSchema:
			refused <- store.ErrNewSchema
		case exitNoUpgradeCopy:
			refused <- store.ErrNoUpgradeCopy
		case 0, exitOtherDaemon:
		default:
			why := lastLine(logPath(home), from)
			if why == "" {
				why = cmd.ProcessState.String()
			}
			refused <- fmt.Errorf("the a2p2 daemon could not start: %s (see %s)", why, logPath(home))
		}
	}()
	return refused, nil
}

// lastLine is the last line written to the log since it had the size from.
func lastLine(path string, from int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	if st.Size() < from {
		from = 0 // it was rotated
	}
	b, err := io.ReadAll(io.NewSectionReader(f, max(from, st.Size()-lastLineMax), lastLineMax))
	if err != nil {
		return ""
	}
	b = bytes.TrimSpace(b)
	return strings.TrimPrefix(string(b[bytes.LastIndexByte(b, '\n')+1:]), "a2p2: ")
}
