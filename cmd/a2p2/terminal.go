package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

var terminal = isTerminal

var stdin = bufio.NewReader(os.Stdin)

var stdinEnded bool

func ask(prompt string) string {
	if stdinEnded {
		return ""
	}
	fmt.Fprint(os.Stderr, prompt)
	line, err := stdin.ReadString('\n')
	if err != nil {
		stdinEnded = true
	}
	return strings.TrimSpace(line)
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
