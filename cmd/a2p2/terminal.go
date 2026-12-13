package main

// A person's answer at a terminal: whether the input is one, and ask.

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// terminal reports whether stdin is a terminal. A person's decisions are
// asked for there and not through a pipe, which keeps them out of what an
// agent's tools do; it does not prove a person answered, since a program
// running as this user can drive a terminal or call the socket directly.
// It asks the terminal driver (a character device such as /dev/null is
// not a terminal); see tty_unix.go.
var terminal = isTerminal

var stdin = bufio.NewReader(os.Stdin)

// stdinEnded is set when input ended (EOF, or a read error): a terminal
// reads again after its end-of-file character and would wait for more, so
// every later prompt is refused without reading.
var stdinEnded bool

// ask prints the prompt and returns the answer, "" once input has ended,
// which every prompt takes as a refusal.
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

// askYes is ask for a yes/no decision: y or yes in any case is yes, and
// anything else is no. When no answer came, because input ended, it says
// so and that nothing changed.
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
