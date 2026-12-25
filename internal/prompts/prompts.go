// Package prompts holds the permission prompts that the agent sessions of this
// computer show now, and takes a person's answer to one of them (D234).
//
// Interface: a Source is one program that asks; the Board is what the page, Remote
// Control and the commands use.
//
// Never:
//   - answer without a person who read exactly this prompt: no default, no rule, no
//     answer in advance. Without an answer the program goes on as without a2p2;
//   - allow what was not shown whole;
//   - store or log a prompt, or put its text into an error.
package prompts

import (
	"context"
	"time"
)

// Prompt is one open permission prompt. Its texts come from the program: escape
// them before you show them.
type Prompt struct {
	ID      string    `json:"id"` // of the program; the Board gives out its own
	Harness string    `json:"harness"`
	Session string    `json:"session"`
	Name    string    `json:"name,omitempty"` // of the session
	Folder  string    `json:"folder"`         // absolute, or it can only be denied
	Tool    string    `json:"tool"`
	Text    string    `json:"text"`  // everything the program would show or run, whole
	Whole   bool      `json:"whole"` // false: only Deny may be answered
	Since   time.Time `json:"since"`

	// Lost: the program still asks, but the way to answer from here is gone. The
	// Board drops it and says "gone". A prompt that is left out was answered there.
	Lost bool `json:"-"`
}

// Verdict is a person's answer.
type Verdict string

const (
	Once Verdict = "once"
	Deny Verdict = "deny"
)

// Outcome is what became of an answer.
type Outcome string

const (
	Done    Outcome = "done"
	Already Outcome = "already" // somebody answered before
	Gone    Outcome = "gone"    // it can no longer be answered from here
	Given   Outcome = "given"   // it reached the program; whether it was the first is not known
)

// Source is one program. Run watches until ctx ends and calls set with all open
// prompts whenever they change; it returns when the program is not there and is
// started again later by the caller. Answer is called at most once for a prompt.
type Source interface {
	Harness() string
	Run(ctx context.Context, set func([]Prompt)) error
	Answer(ctx context.Context, id string, v Verdict) (Outcome, error)
}
