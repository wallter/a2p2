package localapi

import (
	"context"

	"github.com/wallter/a2p2/internal/node"
)

type (
	AgentStatusReq struct {
		Agent   string              `json:"agent"`
		Session string              `json:"session,omitempty"`
		State   string              `json:"state,omitempty"`
		Doing   *string             `json:"doing,omitempty"`
		Model   *string             `json:"model,omitempty"`
		Context *AgentStatusContext `json:"context,omitempty"`
		Usage   *AgentStatusUsage   `json:"usage,omitempty"`
		Last    *string             `json:"last,omitempty"`
	}

	AgentStatusContext struct {
		Used  *int64 `json:"used,omitempty"`
		Limit *int64 `json:"limit,omitempty"`
	}

	AgentStatusUsage struct {
		Input   *int64   `json:"input,omitempty"`
		Output  *int64   `json:"output,omitempty"`
		CostUSD *float64 `json:"cost_usd,omitempty"`
	}

	AgentStatusListReq struct {
		Previews bool `json:"previews,omitempty"`
	}

	AgentStatusResp struct {
		Agents []node.AgentStatusView `json:"agents"`
	}
)

func (r AgentStatusReq) report() node.StatusReport {
	out := node.StatusReport{Agent: r.Agent, Session: r.Session, State: r.State, Doing: r.Doing, Model: r.Model, Last: r.Last}
	if c := r.Context; c != nil {
		out.Context = &node.ContextReport{Used: c.Used, Limit: c.Limit}
	}
	if u := r.Usage; u != nil {
		out.Usage = &node.UsageReport{Input: u.Input, Output: u.Output, CostUSD: u.CostUSD}
	}
	return out
}

func (c *Client) ReportAgentStatus(ctx context.Context, r AgentStatusReq) error {
	return c.Call(ctx, "agent_status", r, nil)
}

func (c *Client) AgentStatuses(ctx context.Context, previews bool) ([]node.AgentStatusView, error) {
	var out AgentStatusResp
	err := c.Call(ctx, "agent_status/list", AgentStatusListReq{Previews: previews}, &out)
	return out.Agents, err
}

func handleAgentStatus(mux *route, s *node.Surface) {
	handle(mux, "agent_status", func(ctx context.Context, r AgentStatusReq) (Empty, error) {
		return Empty{}, s.ReportAgentStatus(ctx, r.report())
	})
	handle(mux, "agent_status/list", func(_ context.Context, r AgentStatusListReq) (AgentStatusResp, error) {
		return AgentStatusResp{Agents: s.AgentStatuses(r.Previews)}, nil
	})
}
