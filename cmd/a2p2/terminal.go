package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

const maxAskLineBytes = 64 << 10

var terminal = isTerminal

func (c *cmd) ask(prompt string) string {
	if c.inEnded {
		return ""
	}
	errOut := c.stderr()
	in := c.reader()
	fmt.Fprint(errOut, prompt)
	var out []byte
	oversized := false
	for {
		frag, err := in.ReadSlice('\n')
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
			c.inEnded = true
			break
		}
	}
	if oversized {
		fmt.Fprintf(errOut, "input line exceeds %d bytes\n", maxAskLineBytes)
		return ""
	}
	return strings.TrimSpace(string(out))
}

func (c *cmd) personAtTerminal(command string) error {
	if _, env := agentShell(); env != "" {
		return fmt.Errorf("a2p2 %s is for the person at this machine, and this shell belongs to an agent (%s is set). "+
			"Run it in your own terminal", command, env)
	}
	if !c.isTerminal() {
		return fmt.Errorf("%w: a2p2 %s is for the person at this machine, so it needs a terminal", errNoTerminal, command)
	}
	return nil
}

func (c *cmd) askYes(prompt string) bool {
	a := c.ask(prompt)
	if a == "" && c.inEnded {
		fmt.Fprintln(c.stderr(), "no answer: nothing changed")
		return false
	}
	switch strings.ToLower(a) {
	case "y", "yes":
		return true
	}
	return false
}
