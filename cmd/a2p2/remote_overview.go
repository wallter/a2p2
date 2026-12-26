// What waits at the other computers: a2p2 remote alone.
package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/prompts"
	"github.com/wallter/a2p2/internal/remote"
)

const (
	// listTries is how often the list is asked for until every computer answered or
	// its time ran out. The daemon waits up to 3 s each time.
	listTries = 5
	// lookAtOnce is how many computers are asked at a time what waits there.
	lookAtOnce = 4
	// promptLineRunes is how much of a prompt its line shows; remote answer shows it whole.
	promptLineRunes = 80
)

// waitsThere is one computer and what waits there. Failed says why the rest is
// missing, and NoPrompts why the permission prompts are.
type waitsThere struct {
	localapi.Computer
	Failed    string                `json:"failed,omitempty"`
	Mail      *localapi.RemoteMail  `json:"mail,omitempty"`
	Prompts   *localapi.PromptsResp `json:"prompts,omitempty"`
	NoPrompts string                `json:"no_prompts,omitempty"`
	Sessions  []node.LiveSession    `json:"sessions,omitempty"` // those that wait
}

func (c *cmd) remoteOverview() error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	var r localapi.ComputersResp
	for i := range listTries {
		r = localapi.ComputersResp{}
		if err := cl.Call(c.ctx, "remote/list", localapi.ComputersReq{Again: i == 0}, &r); err != nil {
			return err
		}
		if !slices.ContainsFunc(r.Computers, func(o localapi.Computer) bool { return o.State == remote.StateAsking }) {
			break
		}
	}
	noPrompts := ""
	if c.personAtTerminal("remote") != nil {
		noPrompts = "permission prompts are shown only to a person at a terminal"
	}
	all := make([]waitsThere, len(r.Computers))
	slots := make(chan struct{}, lookAtOnce)
	var wg sync.WaitGroup
	for i, o := range r.Computers {
		all[i].Computer = o
		if o.State != remote.StateReady {
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			if err := c.lookThere(cl, &all[i], noPrompts); err != nil {
				all[i].Failed = err.Error()
			}
		})
	}
	wg.Wait()
	if c.interrupted() {
		return c.stopFor(nothingChanged)
	}
	raw, err := json.Marshal(map[string]any{"computers": all})
	if err != nil {
		return err
	}
	return c.writeReply(raw, func(out io.Writer) { printOverview(out, all) })
}

func (c *cmd) lookThere(cl *localapi.Client, w *waitsThere, noPrompts string) error {
	ask := func(op string, resp any) error {
		return cl.Call(c.ctx, "remote/ask", localapi.RemoteAskReq{Computer: w.ID, Op: op}, resp)
	}
	if slices.Contains(w.May, remote.Approve) {
		if w.NoPrompts = noPrompts; noPrompts == "" {
			w.Prompts = &localapi.PromptsResp{}
			if err := ask("prompts", w.Prompts); err != nil {
				return err
			}
		}
	}
	w.Mail = &localapi.RemoteMail{}
	if err := ask("mail", w.Mail); err != nil {
		return err
	}
	var found node.LiveSessions
	if err := ask("sessions", &found); err != nil {
		return err
	}
	for _, s := range found.Sessions {
		if s.State == node.SessionPermission || s.State == node.SessionQuestion {
			w.Sessions = append(w.Sessions, s)
		}
	}
	return nil
}

func printOverview(out io.Writer, all []waitsThere) {
	if len(all) == 0 {
		fmt.Fprintln(out, "No other computer shares a room with this one.")
	}
	for _, w := range all {
		fmt.Fprintf(out, "%s  %s  %s\n", w.short(), display.EscapeDisplay(w.Name), stateWords(w.Computer))
		if w.State == remote.StateReady {
			printWaits(out, w)
		}
	}
}

// short stands for the computer in a command: its name is its own choice, and may
// be anything.
func (w waitsThere) short() string { return w.ID[:min(8, len(w.ID))] }

func stateWords(o localapi.Computer) string {
	switch o.State {
	case remote.StateReady:
		words := "ready: you can read there, not write"
		if slices.Contains(o.May, remote.Write) {
			words = "ready: you can read and write there"
		}
		if slices.Contains(o.May, remote.Approve) {
			words += ", and answer permission prompts"
		}
		return words
	case remote.StateAsking:
		return "no answer yet"
	case remote.StateUnreachable:
		return o.Why + " (since " + clock(o.Since) + ")"
	}
	return o.Why
}

func printWaits(out io.Writer, w waitsThere) {
	shown := map[string]bool{} // sessions whose prompt has a line
	waits := false
	if w.Prompts != nil {
		waits = printPromptLines(out, w, shown)
	}
	if w.Mail != nil {
		waits = printQuestionsThere(out, w) || waits
	}
	for _, s := range w.Sessions {
		if shown[s.ID] {
			continue
		}
		waits = true
		fmt.Fprintf(out, "  %s session %s in %s is %s. Answer it there, in the session.\n", inWords(s.Harness),
			inWords(cmp.Or(s.Name, "without a name")), inWords(s.Folder), inWords(string(s.State)))
	}
	if w.Mail != nil && len(w.Mail.Replies) > 0 {
		waits = true
		fmt.Fprintf(out, "  %d unread message(s) for you: a2p2 remote history %s\n", len(w.Mail.Replies), w.short())
	}
	if w.NoPrompts != "" {
		fmt.Fprintf(out, "  (%s)\n", w.NoPrompts)
	}
	switch {
	case w.Failed != "":
		fmt.Fprintf(out, "  It did not say all that waits: %s\n", display.EscapeDisplay(w.Failed))
	case !waits && w.NoPrompts == "":
		fmt.Fprintln(out, "  Nothing waits for you there.")
	}
}

func printPromptLines(out io.Writer, w waitsThere, shown map[string]bool) bool {
	odd := 0
	for _, p := range w.Prompts.Prompts {
		if !prompts.ValidID(p.ID) {
			odd++
			continue
		}
		shown[p.Session] = true
		line, _, more := strings.Cut(p.Text, "\n")
		if rs := []rune(line); len(rs) > promptLineRunes {
			line, more = string(rs[:promptLineRunes]), true
		}
		if more {
			line += " ..."
		}
		fmt.Fprintf(out, "  %s session %s asks to use %s: %s\n    a2p2 remote answer %s %s shows all of it and asks you\n", inWords(p.Harness),
			inWords(cmp.Or(p.Name, p.Session)), inWords(p.Tool), inWords(line), w.short(), p.ID[:promptIDShown])
	}
	if odd > 0 {
		fmt.Fprintf(out, "  (%d more prompt(s) that this a2p2 does not understand: answer in the session itself)\n", odd)
	}
	if w.Prompts.More {
		fmt.Fprintln(out, "  (and newer prompts: answer these first)")
	}
	return len(w.Prompts.Prompts) > 0
}

func printQuestionsThere(out io.Writer, w waitsThere) bool {
	for _, e := range w.Mail.Questions {
		printFarEntry(out, e, true)
		id := entryID(e)
		switch {
		case !slices.Contains(w.May, remote.Write):
			fmt.Fprintln(out, "    answer it there: from here you may only read")
		case id != "" && strings.Trim(id, "0123456789abcdef") == "": // it stands in a command
			fmt.Fprintf(out, "    a2p2 remote send %s --reply-to %s TEXT\n", w.short(), id)
		}
	}
	if w.Mail.More {
		fmt.Fprintln(out, "  (and newer questions: answer these first)")
	}
	return len(w.Mail.Questions) > 0
}
