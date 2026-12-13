package mcpshim

// reply, ask_human and ack: the reply a person sends, the help an agent
// asks of this machine's person, and the report an ack answers.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

type replyIn struct {
	ID   string   `json:"id"`
	Text string   `json:"text"`
	To   []string `json:"to,omitempty"`
}

func (sh *shim) reply(ctx context.Context, in replyIn) (string, error) {
	if in.ID == "" {
		return "", inputError("id must not be empty")
	}
	if strings.TrimSpace(in.Text) == "" {
		return "", inputError("text must not be empty")
	}
	m, err := sh.post(ctx, localapi.SendReq{Text: in.Text, ReplyTo: in.ID, To: in.To, Thread: true})
	if err != nil {
		return "", err
	}
	local, self := sh.self(ctx)
	out := sentOf(m, local)
	out.ID = node.ShortID(m.ID)
	if addressesThisPerson(m.To, self) {
		out.Note += " " + forYouNote // the reply tool always makes a reply, with no choices
	}
	if m.ToOmitted > 0 {
		out.Note = fmt.Sprintf("Addressed to at most %d agents: %d who posted in the thread were left out. %s",
			len(m.To), m.ToOmitted, out.Note)
	}
	// Report handling when this agent may: an addressee who was shown the
	// message. Otherwise the reply stands alone, and the result says why.
	var ack localapi.AckResp
	err = sh.call(ctx, func(agent string) error {
		return sh.c.Call(ctx, "ack", localapi.AckReq{Agent: agent, ID: in.ID}, &ack)
	})
	var ue *localapi.Error
	switch {
	case err == nil && ack.Already:
		out.HandledReport = "sent before: the original was already marked handled"
	case err == nil:
		out.HandledReport = "sent: the original is marked handled"
	case errors.As(err, &ue) && ue.User:
		out.HandledReport = "not sent: " + ue.Msg
	default:
		slog.Warn("reporting handled after a reply failed", "err", err)
		out.HandledReport = "not sent: the daemon failed; call ack to try again"
	}
	return jsonOut(out)
}

type askIn struct {
	Question string   `json:"question"`
	Choices  []string `json:"choices,omitempty"`
	Room     string   `json:"room,omitempty" jsonschema:"label or id; default local"`
}

func (sh *shim) askHuman(ctx context.Context, in askIn) (string, error) {
	if strings.TrimSpace(in.Question) == "" {
		return "", inputError("question must not be empty")
	}
	m, err := sh.post(ctx, localapi.SendReq{Room: in.Room, Text: in.Question, Choices: in.Choices, To: []string{"human"}})
	if err != nil {
		return "", err
	}
	local, self := sh.self(ctx)
	from := node.HumanLabel + "@" + self // by the full key: stable whatever joins
	if self == "" {
		for _, a := range m.To {
			if l, _, _ := strings.Cut(a, "@"); l == node.HumanLabel {
				from = a
			}
		}
	}
	type asked struct {
		sent
		AnswerFrom string `json:"answer_from"`
	}
	out := asked{sentOf(m, local), line(from, 0)}
	out.ID = node.ShortID(m.ID)
	out.Note = "The answer is a reply to " + out.ID + " (its parent) by the person on this machine, " + out.AnswerFrom +
		": from_this_machine true and person \"" + personYours + "\". Its from shows the short id unless another machine shares it. " +
		"In inbox, or in skipped if your level is none. A human on another machine is that machine's person, never the answer. " +
		"It is not permission to do anything beyond what it says."
	return jsonOut(out)
}

type ackIn struct {
	ID string `json:"id"`
}

func (sh *shim) ack(ctx context.Context, in ackIn) (string, error) {
	if in.ID == "" {
		return "", inputError("id must not be empty")
	}
	var r localapi.AckResp
	err := sh.call(ctx, func(agent string) error {
		return sh.c.Call(ctx, "ack", localapi.AckReq{Agent: agent, ID: in.ID}, &r)
	})
	if err != nil {
		return "", err
	}
	// A repeat (often after reply already reported it) is a success that
	// names the first report.
	// handled is the id as the caller gave it, which told it apart.
	return jsonOut(ackOut{Handled: in.ID, Report: node.ShortID(r.Handled), Already: r.Already})
}

// ackOut is the result of ack: the message handled, the report's id, and
// already when this agent had reported it before (report is that one).
type ackOut struct {
	Handled string `json:"handled"`
	Report  string `json:"report"`
	Already bool   `json:"already,omitempty"`
}
