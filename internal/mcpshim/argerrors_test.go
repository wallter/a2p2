package mcpshim

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestARefusedArgumentNamesTheValidOnesAndNoValue(t *testing.T) {
	t.Parallel()
	none := localapi.NewClient("/nonexistent.sock")
	full := serveTest(t, newShim(none, "h", "l", "").server("v"))
	lead := newWorkerServer(newShim(none, "h", "w", ""), "lead@00000000", "v")
	workerSession := serveTest(t, lead)
	const secret = "zqsecret"
	const send = "allow_secret, ask_handled, client_ref, files, replaces, reply_to, room, text, to"
	for _, c := range []struct {
		cs   *mcp.ClientSession
		tool string
		args any
		want string
	}{
		{full, "send", map[string]any{"message": secret}, `unknown argument "message"; missing argument "text"; valid: ` + send},
		{full, "send", map[string]any{"txt": secret}, `unknown argument "txt" (did you mean "text"?); missing argument "text"; valid: ` + send},
		{full, "send", map[string]any{"text": "x", "Reply-To": secret}, `unknown argument "Reply-To" (did you mean "reply_to"?); valid: ` + send},
		{full, "inbox", map[string]any{"wait": 7}, `unknown argument "wait" (did you mean "wait_seconds"?); valid: after, before, fetch, first, from, level, limit, max_bytes, peek, recent, room, seen, skipped, thread, wait_seconds`},
		{full, "ack", map[string]any{"id": "a", secret + " is my message": 1}, `unknown argument; valid: id`},
		{full, "send", map[string]any{"text": 918273}, `argument "text" must be a string`},
		{full, "send", map[string]any{"text": "x", "to": secret}, `argument "to" must be an array of strings`},
		{full, "send", map[string]any{"text": "x", "to": []any{secret, 4}}, `argument "to" must be an array of strings`},
		{full, "send", map[string]any{"text": "x", "ask_handled": secret}, `argument "ask_handled" must be a boolean`},
		{full, "inbox", map[string]any{"limit": 1.5}, `argument "limit" must be an integer`},
		{full, "reply", map[string]any{}, `missing argument "id"; missing argument "text"; valid: id, text, to`},
		{full, "send", []any{secret}, `arguments must be a JSON object; valid: ` + send},
		{workerSession, "send", map[string]any{"text": "x", "to": []any{secret}}, `unknown argument "to"; valid: reply_to, text`},
	} {
		res, err := c.cs.CallTool(t.Context(), &mcp.CallToolParams{Name: c.tool, Arguments: c.args})
		if err != nil {
			t.Fatal(err)
		}
		text := res.Content[0].(*mcp.TextContent).Text
		var r localapi.Refusal
		if !res.IsError || json.Unmarshal([]byte(text), &r) != nil || r.Code != node.ErrorInvalid || r.Error != c.want {
			t.Errorf("%s %v:\n got %s\nwant %s", c.tool, c.args, text, c.want)
		}
		if strings.Contains(text, secret) || strings.Contains(text, "918273") || strings.Contains(text, "\n") {
			t.Errorf("%s %v repeats a value or spans lines: %s", c.tool, c.args, text)
		}
	}
}
