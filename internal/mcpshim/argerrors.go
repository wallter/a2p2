package mcpshim

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// The SDK checks a call's arguments against the tool's schema before the
// handler runs. Its message repeats values, which can be message text, and
// names no valid argument, so it is replaced by one built from that schema.

type argSchema struct {
	Type       any                  `json:"type"`
	Items      *argSchema           `json:"items"`
	Properties map[string]argSchema `json:"properties"`
	Required   []string             `json:"required"`
}

// explainRefusedArgs rewrites res when the SDK refused the call: only then
// does a tool result carry a Go error, since add builds its own refusals.
func explainRefusedArgs(ctx context.Context, next mcp.MethodHandler, req mcp.Request, res mcp.Result) {
	out, _ := res.(*mcp.CallToolResult)
	call, ok := req.(*mcp.CallToolRequest)
	if out == nil || !ok || !out.IsError || out.GetError() == nil {
		return
	}
	var schema argSchema
	listed, err := next(ctx, "tools/list", &mcp.ListToolsRequest{Session: call.Session, Params: &mcp.ListToolsParams{}})
	if list, _ := listed.(*mcp.ListToolsResult); err == nil && list != nil {
		for _, t := range list.Tools {
			if b, err := json.Marshal(t.InputSchema); err == nil && t.Name == call.Params.Name {
				_ = json.Unmarshal(b, &schema)
			}
		}
	}
	slog.Warn("tool failed", "tool", call.Params.Name, "code", node.ErrorInvalid)
	text, _ := jsonOut(localapi.Refusal{Error: argProblem(schema, call.Params.Arguments), Code: node.ErrorInvalid})
	out.Content = []mcp.Content{&mcp.TextContent{Text: text}}
}

// movedFromInbox says of each argument inbox no longer has what to do instead.
// A session that began with an older program still has it in its tool list.
var movedFromInbox = map[string]string{
	"level":     `"level" moved to whoami: call whoami {"level":"all"} (add "room" for one room)`,
	"limit":     `"limit" is gone: set "recent" (1-50) for earlier messages; unread mail comes as far as it fits, so read again while "more" shows`,
	"first":     `"first" is gone: filter with "from"`,
	"max_bytes": `"max_bytes" is gone: leave it out, a page is as large as this harness shows`,
}

func argProblem(s argSchema, raw json.RawMessage) string {
	names := slices.Sorted(maps.Keys(s.Properties))
	valid := "valid: " + strings.Join(names, ", ")
	args := map[string]json.RawMessage{}
	if len(raw) > 0 && json.Unmarshal(raw, &args) != nil {
		return "arguments must be a JSON object; " + valid
	}
	var problems []string
	listNames := false
	for _, k := range slices.Sorted(maps.Keys(args)) {
		p, known := s.Properties[k]
		// The regular inbox, not a worker's: it alone has thread.
		if _, regular := s.Properties["thread"]; !known && regular && movedFromInbox[k] != "" {
			problem := movedFromInbox[k]
			var level string
			if k == "level" && json.Unmarshal(args[k], &level) == nil && store.ValidLevel(level) {
				problem = strings.Replace(problem, strconv.Quote(store.LevelAll), strconv.Quote(level), 1)
			}
			problems = append(problems, problem)
			continue
		}
		switch {
		case !known:
			problem := "unknown argument"
			if plainName(k) {
				problem += " " + strconv.Quote(k)
				if c := closest(k, names); c != "" {
					problem += " (did you mean " + strconv.Quote(c) + "?)"
				}
			}
			problems, listNames = append(problems, problem), true
		case !p.accepts(args[k]):
			problems = append(problems, "argument "+strconv.Quote(k)+" must be "+p.expected())
		}
	}
	for _, k := range s.Required {
		if _, ok := args[k]; !ok {
			problems, listNames = append(problems, "missing argument "+strconv.Quote(k)), true
		}
	}
	if len(problems) == 0 {
		problems, listNames = []string{"invalid arguments"}, true
	}
	if listNames {
		problems = append(problems, valid)
	}
	return strings.Join(problems, "; ")
}

// plainName reports whether an unknown key looks like a name. Anything else
// could be text put where a name belongs, and is not repeated.
func plainName(k string) bool {
	return len(k) <= 32 && strings.IndexFunc(k, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-')
	}) < 0 && k != ""
}

func (s argSchema) types() []string {
	switch t := s.Type.(type) {
	case string:
		return []string{t}
	case []any:
		var out []string
		for _, v := range t {
			if name, ok := v.(string); ok {
				out = append(out, name)
			}
		}
		return out
	}
	return nil
}

func (s argSchema) accepts(raw json.RawMessage) bool {
	var v any
	if json.Unmarshal(raw, &v) != nil || len(s.types()) == 0 {
		return true
	}
	got := "null"
	switch v := v.(type) {
	case string:
		got = "string"
	case bool:
		got = "boolean"
	case float64:
		got = "number"
		if v == math.Trunc(v) {
			got = "integer"
		}
	case map[string]any:
		got = "object"
	case []any:
		got = "array"
		var items []json.RawMessage
		if s.Items != nil && json.Unmarshal(raw, &items) == nil {
			for _, item := range items {
				if !s.Items.accepts(item) {
					return false
				}
			}
		}
	}
	return slices.Contains(s.types(), got)
}

func (s argSchema) expected() string {
	t := slices.DeleteFunc(s.types(), func(t string) bool { return t == "null" })
	switch name := strings.Join(t, " or "); {
	case name == "array" && s.Items != nil:
		return "an array of " + strings.Join(s.Items.types(), " or ") + "s"
	case name == "array" || name == "integer" || name == "object":
		return "an " + name
	default:
		return "a " + name
	}
}

// closest is the one valid name k evidently means: the same but for case and
// separators, one that begins or is begun by it, or a small misspelling.
// It is empty when none or several fit.
func closest(k string, names []string) string {
	plain := func(s string) string { return strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(s)) }
	a := plain(k)
	for _, fits := range []func(b string) bool{
		func(b string) bool { return a == b },
		func(b string) bool {
			return min(len(a), len(b)) >= 4 && (strings.HasPrefix(a, b) || strings.HasPrefix(b, a))
		},
		func(b string) bool { return editDistance(a, b) <= min(2, len(b)/3) },
	} {
		var found []string
		for _, name := range names {
			if fits(plain(name)) {
				found = append(found, name)
			}
		}
		if len(found) == 1 {
			return found[0]
		}
	}
	return ""
}

func editDistance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(a); i++ {
		diag := row[0]
		row[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			diag, row[j] = row[j], min(row[j]+1, row[j-1]+1, diag+cost)
		}
	}
	return row[len(b)]
}
