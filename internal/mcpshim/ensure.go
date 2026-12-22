package mcpshim

import (
	"context"
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// startsDaemon has every tool call begin with a running daemon, as every CLI
// command does. Nothing else in the server starts one.
func (sh *shim) startsDaemon(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if call, ok := req.(*mcp.CallToolRequest); ok && sh.ensureDaemon != nil {
			if err := sh.ensureDaemon(ctx); err != nil {
				return refused(call.Params.Name, err), nil
			}
		}
		return next(ctx, method, req)
	}
}

func refused(tool string, err error) *mcp.CallToolResult {
	r := refusalOf(err)
	slog.Warn("tool failed", "tool", tool, "code", r.Code)
	text, _ := jsonOut(r)
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}
