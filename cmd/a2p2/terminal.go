package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
)

const maxAskLineBytes = 64 << 10

var terminal = isTerminal

type answerLine struct {
	text             []byte
	ended, oversized bool
}

func readAnswer(in *bufio.Reader) (a answerLine) {
	for {
		frag, err := in.ReadSlice('\n')
		if !a.oversized {
			if len(a.text)+len(frag) > maxAskLineBytes {
				a.oversized, a.text = true, nil
			} else {
				a.text = append(a.text, frag...)
			}
		}
		switch {
		case err == nil:
			return a
		case !errors.Is(err, bufio.ErrBufferFull):
			a.ended = true
			return a
		}
	}
}

// dropTypedAhead forgets what was typed before a question is shown: a yes
// given ahead is not a yes to it.
func (c *cmd) dropTypedAhead() {
	if c.in != nil {
		_, _ = c.in.Discard(c.in.Buffered())
	}
	if c.rawIn == nil && isTerminal() {
		flushInput(os.Stdin)
	}
}

// ask puts a question and gives the line typed, or "" when there is none. A
// signal ends it: stopped then says so.
func (c *cmd) ask(prompt string) string {
	if c.ctx.Err() != nil {
		c.halted = c.stopFor(nothingChanged)
	}
	if c.inEnded || c.halted != nil {
		return ""
	}
	errOut := c.stderr()
	in := c.reader()
	fmt.Fprint(errOut, prompt)
	a, err := interruptible(c, nothingChanged, func() (answerLine, error) { return readAnswer(in), nil })
	if err != nil {
		c.halted = err
		return ""
	}
	c.inEnded = a.ended
	if a.oversized {
		fmt.Fprintf(errOut, "input line exceeds %d bytes\n", maxAskLineBytes)
		return ""
	}
	return strings.TrimSpace(string(a.text))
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
