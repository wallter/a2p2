package localapi

// What each agent on this machine is doing (D116): the hooks report it, the
// CLI and the page read it. In the daemon's memory only; nothing here is
// stored or logged.

import (
	"context"

	"github.com/wallter/a2p2/internal/node"
)

type (
	// AgentStatusReq is one normalised report (POST /v2/agent_status). A
	// field left out keeps its value; nothing is zeroed by a report.
	AgentStatusReq struct {
		Agent   string              `json:"agent"`
		Session string              `json:"session,omitempty"`
		State   string              `json:"state,omitempty"` // working, idle, waiting, ended or unknown; empty for a metric-only report
		Doing   *string             `json:"doing,omitempty"`
		Model   *string             `json:"model,omitempty"`
		Context *AgentStatusContext `json:"context,omitempty"`
		Usage   *AgentStatusUsage   `json:"usage,omitempty"`
		Last    *string             `json:"last,omitempty"`
	}
	// AgentStatusContext is the window's use; either part may be left out.
	AgentStatusContext struct {
		Used  *int64 `json:"used,omitempty"`
		Limit *int64 `json:"limit,omitempty"`
	}
	// AgentStatusUsage is the session's use; any part may be left out.
	AgentStatusUsage struct {
		Input   *int64   `json:"input,omitempty"`
		Output  *int64   `json:"output,omitempty"`
		CostUSD *float64 `json:"cost_usd,omitempty"`
	}
	// AgentStatusListReq asks for the entries (POST /v2/agent_status/list);
	// Previews adds each agent's last message.
	AgentStatusListReq struct {
		Previews bool `json:"previews,omitempty"`
	}
	// AgentStatusResp is every entry, by label.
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

// ReportAgentStatus sends one report. A label that is not registered here is
// dropped by the daemon without an error.
func (c *Client) ReportAgentStatus(ctx context.Context, r AgentStatusReq) error {
	return c.Call(ctx, "agent_status", r, nil)
}

// AgentStatuses lists what the agents on this machine are doing.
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
