package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const maxAskLineBytes = 64 << 10

var terminal = isTerminal

var stdin = bufio.NewReader(os.Stdin)

var stdinEnded bool

func ask(prompt string) string {
	if stdinEnded {
		return ""
	}
	fmt.Fprint(os.Stderr, prompt)
	var out []byte
	oversized := false
	for {
		frag, err := stdin.ReadSlice('\n')
		if !oversized {
			if len(out)+len(frag) > maxAskLineBytes {
				oversized = true
				out = nil
			} else {
				out = append(out, frag...)
			}
		}
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) || err != nil {
			stdinEnded = true
			break
		}
	}
	if oversized {
		fmt.Fprintf(os.Stderr, "input line exceeds %d bytes\n", maxAskLineBytes)
		return ""
	}
	return strings.TrimSpace(string(out))
}

func personAtTerminal(command string) error {
	if _, env := agentShell(); env != "" {
		return fmt.Errorf("a2p2 %s is for the person at this machine, and this shell belongs to an agent (%s is set). "+
			"Run it in your own terminal", command, env)
	}
	if !terminal() {
		return fmt.Errorf("%w: a2p2 %s is for the person at this machine, so it needs a terminal", errNoTerminal, command)
	}
	return nil
}

func askYes(prompt string) bool {
	a := ask(prompt)
	if a == "" && stdinEnded {
		fmt.Fprintln(os.Stderr, "no answer: nothing changed")
		return false
	}
	switch strings.ToLower(a) {
	case "y", "yes":
		return true
	}
	return false
}
