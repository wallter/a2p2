// The permission prompts of another computer: a2p2 remote prompts and answer.
package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/prompts"
)

const promptIDShown = 8 // of its 26 letters and digits

// promptsThere lists them, or answers the one that id names. Both take a person at
// a terminal; --person is not enough.
func (c *cmd) promptsThere(on, id string) error {
	verb := "remote prompts"
	if id != "" {
		verb = "remote answer"
	}
	if err := c.personAtTerminal(verb); err != nil {
		return err
	}
	var r localapi.PromptsResp
	if id == "" {
		return c.there(on, "prompts", nil, "", &r, func(out io.Writer) { printPrompts(out, r) })
	}
	if *c.json {
		return usagef("--json asks no questions, and a prompt is answered only after a person read it")
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	// Another computer can take the name while the person reads.
	var found localapi.ComputersResp
	if err := cl.Call(c.ctx, "remote/list", localapi.ComputersReq{Named: on}, &found); err != nil {
		return err
	}
	if len(found.Computers) != 1 {
		return errors.New("the daemon did not say which computer that is")
	}
	computer := found.Computers[0]
	ask := localapi.RemoteAskReq{Computer: computer.ID, Op: "prompts"}
	if err := cl.Call(c.ctx, "remote/ask", ask, &r); err != nil {
		return err
	}
	named := slices.DeleteFunc(slices.Clone(r.Prompts), func(p prompts.Card) bool {
		return !prompts.ValidID(p.ID) || !strings.HasPrefix(p.ID, strings.ToUpper(id))
	})
	if len(named) != 1 {
		return refusal(node.ErrorNotFound, "%d open prompts there have an id that begins so: a2p2 remote prompts lists them", len(named))
	}
	p := named[0]
	out := replyOutput{w: c.stdout()}
	printPrompt(&out, p)
	fmt.Fprintf(&out, "The session is on %s (%s).\n", inWords(cmp.Or(computer.Name, "a computer without a name")), computer.ID[:min(8, len(computer.ID))])
	if out.err != nil {
		return out.err // it was not shown
	}
	verdict := prompts.Verdict("")
	if p.Whole {
		switch strings.ToLower(c.ask("Allow this once? Type yes or no, or Enter to leave it open: ")) {
		case "yes":
			verdict = prompts.Once
		case "no":
			verdict = prompts.Deny
		}
	} else if c.askYes("Deny it? Type yes, or Enter to leave it open: ") {
		verdict = prompts.Deny
	}
	if verdict == "" {
		return errors.New("not answered; the prompt stays open")
	}
	ask.Op = "answer"
	if ask.Args, err = json.Marshal(localapi.PromptAnswer{ID: p.ID, Hash: p.Hash, Verdict: verdict}); err != nil {
		return err
	}
	var done localapi.PromptAnswered
	if err := cl.Call(c.ctx, "remote/ask", ask, &done); err != nil {
		return err
	}
	switch done.Outcome {
	case prompts.Done:
		fmt.Fprintln(&out, map[prompts.Verdict]string{prompts.Once: "Allowed once.", prompts.Deny: "Denied."}[verdict])
		return out.err
	case prompts.Given:
		fmt.Fprintln(&out, "The session has your answer, but a2p2 cannot tell whether it counted: it may have been answered there first. Look at the session.")
		return out.err
	case prompts.Already:
		return errors.New("already answered; this answer did nothing")
	}
	return errors.New("the prompt is gone; this answer did nothing")
}

func printPrompts(out io.Writer, r localapi.PromptsResp) {
	if len(r.Prompts) == 0 {
		fmt.Fprintln(out, "No session there asks for a permission that you could answer from here.")
	}
	odd := 0
	for _, p := range r.Prompts {
		if !prompts.ValidID(p.ID) {
			odd++
			continue
		}
		printPrompt(out, p)
	}
	if odd > 0 {
		fmt.Fprintf(out, "(%d more that this a2p2 does not understand: answer in the session itself)\n", odd)
	}
	if r.More {
		fmt.Fprintln(out, "(and newer ones: answer these first)")
	}
}

func inWords(s string) string { return display.Isolate(display.EscapeDisplay(s)) }

// printPrompt shows all of it, with an ID that ValidID took. The mark before each line of the text keeps the text
// from looking like a line of a2p2.
func printPrompt(out io.Writer, p prompts.Card) {
	fmt.Fprintf(out, "%s  %s asks to use %s\n  session %s, folder %s, since %s\n", p.ID[:promptIDShown],
		inWords(p.Harness), inWords(p.Tool), inWords(cmp.Or(p.Name, p.Session)), inWords(p.Folder), clock(p.Since.Format(time.RFC3339)))
	for line := range strings.SplitSeq(display.EscapeDisplayText(p.Text), "\n") {
		fmt.Fprintln(out, "  | "+line)
	}
	if p.Harness == "opencode" {
		fmt.Fprintln(out, "  In OpenCode, a no also ends the other open prompts of this session.")
	}
	if !p.Whole {
		fmt.Fprintln(out, "  a2p2 cannot show all of what this would do, so from here it can only be denied.")
	}
}
