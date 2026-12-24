package mcpshim

import (
	"context"
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// startsDaemon has every tool call begin with a running daemon, as every CLI
// command does. Nothing else in the server starts one. If that daemon is of the
// version now installed and this server is not, the call goes over to it: before
// it began, or after the daemon refused it.
func (sh *shim) startsDaemon(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		call, ok := req.(*mcp.CallToolRequest)
		if !ok || sh.ensureDaemon == nil {
			return next(ctx, method, req)
		}
		if err := sh.ensureDaemon(ctx); err != nil {
			return refused(call.Params.Name, err), nil
		}
		if sh.superseded != nil && sh.superseded(ctx, false) {
			return nil, again(nil, nil)
		}
		st := newCall(call.Params.Meta)
		res, err := next(context.WithValue(ctx, callKey{}, st), method, req)
		if st.refused && sh.superseded != nil && ctx.Err() == nil && sh.ensureDaemon(ctx) == nil && sh.superseded(ctx, true) {
			return nil, again(st, res)
		}
		return res, err
	}
}

func refused(tool string, err error) *mcp.CallToolResult {
	r := refusalOf(err)
	slog.Warn("tool failed", "tool", tool, "code", r.Code)
	text, _ := jsonOut(r)
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}
