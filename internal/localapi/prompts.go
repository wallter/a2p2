package localapi

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/prompts"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/sessions"
)

type (
	// PromptAskResp answers the hook of Claude Code. An empty verdict decides nothing.
	PromptAskResp struct {
		Verdict prompts.Verdict `json:"verdict,omitempty"`
	}

	// PromptsResp are the open permission prompts of this computer. Their texts
	// come from the programs: escape them.
	PromptsResp struct {
		Prompts []prompts.Card `json:"prompts"`
		More    bool           `json:"more,omitempty"` // the newer ones did not fit
	}

	// PromptAnswer is a person's answer to the prompt id as hash says it was shown.
	PromptAnswer struct {
		ID      string          `json:"id"`
		Hash    string          `json:"hash"`
		Verdict prompts.Verdict `json:"verdict"`
	}
	PromptAnswered struct {
		Outcome prompts.Outcome `json:"outcome"`
	}
)

// promptBytes bounds a list of prompts, below what one answer may hold.
const promptBytes = remote.MaxResult * 3 / 4

// PromptsOf lists what fits, the prompt that waits longest first.
func PromptsOf(b *prompts.Board) PromptsResp {
	cards, _ := b.Open()
	out := PromptsResp{Prompts: []prompts.Card{}}
	size := 0
	for _, c := range cards {
		j, _ := json.Marshal(c)
		if size += len(j); size > promptBytes {
			out.More = true
			break
		}
		out.Prompts = append(out.Prompts, c)
	}
	return out
}

func answerPrompt(ctx context.Context, b *prompts.Board, r PromptAnswer) (remote.Done, error) {
	c, as, err := b.Answer(ctx, r.ID, r.Hash, r.Verdict)
	if err != nil {
		return remote.Done{}, userErr(err.Error())
	}
	done := remote.Done{Result: PromptAnswered{as}, Became: remote.ResultLate}
	switch as {
	case prompts.Done:
		done.Became = map[prompts.Verdict]string{prompts.Once: remote.ResultAllowed, prompts.Deny: remote.ResultDenied}[r.Verdict]
	case prompts.Given:
		done.Became = map[prompts.Verdict]string{prompts.Once: remote.ResultMaybeAllowed, prompts.Deny: remote.ResultMaybeDenied}[r.Verdict]
	}
	if c.ID != "" {
		done.About = c.Harness + " session " + cmp.Or(c.Name, c.Session)
	}
	return done, nil
}

// AnswerPromptHere answers as the person at the page of this computer. The log
// names this computer.
func AnswerPromptHere(ctx context.Context, s *node.Surface, b *prompts.Board, r PromptAnswer) (any, error) {
	done, err := answerPrompt(ctx, b, r)
	if err != nil {
		return nil, err
	}
	l := remote.Line{Computer: s.MachineID(), Op: "answer", About: done.About, Result: done.Became}
	if l.Did() {
		if err := s.Grants().Note(context.WithoutCancel(ctx), l); err != nil {
			slog.Error("remote control: writing the log", "op", l.Op, "err", err)
		}
	}
	return done.Result, nil
}

func promptHandlers(b *prompts.Board) map[string]remote.Handler {
	return map[string]remote.Handler{
		"prompts": on(func(context.Context, Empty, remote.Ask) (remote.Done, error) {
			return remote.Done{Result: PromptsOf(b)}, nil
		}),
		"answer": on(func(ctx context.Context, r PromptAnswer, _ remote.Ask) (remote.Done, error) {
			return answerPrompt(ctx, b, r)
		}),
	}
}

// promptRoute is for the hook of Claude Code: the call lasts until a person
// answers, or nobody will. There is no call that answers: that takes the page or
// another computer.
func promptRoute(calls CallTable, c *sessions.ClaudePrompts) {
	handle(calls, "prompt/ask", func(ctx context.Context, r sessions.ClaudeAsk) (PromptAskResp, error) {
		if c == nil {
			return PromptAskResp{}, nil
		}
		return PromptAskResp{Verdict: c.Ask(ctx, r)}, nil
	})
}
