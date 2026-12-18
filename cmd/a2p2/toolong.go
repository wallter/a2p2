package main

import (
	"fmt"

	"github.com/wallter/a2p2/internal/core"
)

type tooLongError struct {
	size    int
	text    int
	atLeast bool
}

func (e *tooLongError) Error() string {
	if e.atLeast {
		return fmt.Sprintf("the text is at least %d bytes, over the %d byte limit of one message. Shorten it, split it into several messages, or send it as a file with a2p2 send --file PATH \"what it is\"", e.size, core.MaxBodyBytes)
	}
	return fmt.Sprintf("the text is %d bytes and takes %d bytes once encoded with its choices, over the %d byte limit of one message. Shorten it, split it into several messages, or send it as a file with a2p2 send --file PATH \"what it is\"", e.text, e.size, core.MaxBodyBytes)
}
