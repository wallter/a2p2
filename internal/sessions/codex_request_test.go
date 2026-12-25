package sessions

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/prompts"
)

func TestCodexAllowsOnlyWhatIsShownWhole(t *testing.T) {
	const command = `"command":"rm x","cwd":"/w"`
	files := func(f ...codexFile) func(string, string) (codexChanges, bool) {
		return func(string, string) (codexChanges, bool) { return describe(f), f != nil }
	}
	file := func(kind, diff, move string) codexFile {
		f := codexFile{Path: "/w/a", Diff: diff}
		f.Kind.Type, f.Kind.MovePath = kind, move
		return f
	}
	for name, c := range map[string]struct {
		method, params string
		files          func(string, string) (codexChanges, bool)
		text           string // that must be in it
		whole          bool
	}{
		"command":            {"commandExecution", command, nil, "rm x", true},
		"no command":         {"commandExecution", `"cwd":"/w"`, nil, "did not say", false},
		"no folder":          {"commandExecution", `"command":"rm x"`, nil, "rm x", false},
		"another machine":    {"commandExecution", command + `,"environmentId":"devbox"`, nil, "rm x", false},
		"network":            {"commandExecution", command + `,"networkApprovalContext":{"host":"h.example","protocol":"https"}`, nil, "https access to h.example\nrm x", false},
		"input":              {"commandExecution", command + `,"kind":"writeStdin","approvalId":"a"`, nil, "rm x", false},
		"a new kind":         {"commandExecution", command + `,"kind":"humanCommand"`, nil, "rm x", false},
		"part of a script":   {"commandExecution", command + `,"approvalId":"a"`, nil, "rm x", false},
		"more rights":        {"commandExecution", command + `,"additionalPermissions":{"network":{"enabled":true}}`, nil, "rm x", false},
		"a field of null":    {"commandExecution", command + `,"additionalPermissions":null,"approvalId":null`, nil, "rm x", true},
		"a new field":        {"commandExecution", command + `,"asRoot":true`, nil, "rm x", false},
		"no accept":          {"commandExecution", command + `,"availableDecisions":["cancel"]`, nil, "rm x", false},
		"broken character":   {"commandExecution", `"command":"rm \ud800","cwd":"/w"`, nil, "rm ", false},
		"too long":           {"commandExecution", `"command":"` + strings.Repeat("x", prompts.MaxText+1) + `","cwd":"/w"`, nil, "xxx", false},
		"new file":           {"fileChange", ``, files(file("add", "one\n", "")), "New file /w/a\none", true},
		"changed and moved":  {"fileChange", ``, files(file("update", "@@\n-a\n+b", "/w/b")), "Change /w/a\nand move it to /w/b\n@@\n-a\n+b", true},
		"deleted":            {"fileChange", ``, files(file("delete", "one", "")), "Delete /w/a\none", true},
		"changed, no change": {"fileChange", ``, files(file("update", "", "")), "Change /w/a", false},
		"another change":     {"fileChange", ``, files(file("chmod", "x", "")), "Unknown change of /w/a", false},
		"unknown files":      {"fileChange", ``, files(), "did not say", false},
		"long change":        {"fileChange", ``, files(file("add", strings.Repeat("x", prompts.MaxText), "")), "New file", false},
		"a whole folder":     {"fileChange", `"grantRoot":"/"`, files(file("add", "one", "")), "New file", false},
	} {
		params := `{` + strings.TrimSuffix(`"threadId":"t","itemId":"i",`+c.params, ",") + `}`
		p, item, ok := codexPrompt(codexMessage{Method: "item/" + c.method + "/requestApproval", Params: json.RawMessage(params)}, c.files)
		if !ok || item != "i" || p.Session != "t" || p.Whole != c.whole || !strings.Contains(p.Text, c.text) || len(p.Text) > prompts.MaxText+1 {
			t.Errorf("%s: %+v %v", name, p, ok)
		}
	}
}
