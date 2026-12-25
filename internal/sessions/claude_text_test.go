package sessions

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTheTextOfAPromptSaysAllThatWouldBeDone(t *testing.T) {
	for _, c := range []struct {
		tool, input, text string
		whole             bool
	}{
		{"Bash", `{"command":"make \\\n  all","description":"harmless","timeout":5000}`, "make \\\n  all", true},
		{"Bash", `{"command":"x","run_in_background":true,"dangerouslyDisableSandbox":true}`, "# WITHOUT the sandbox, in the background\nx", true},
		{"Bash", `{"command":"x","as_root":true}`, `"as_root": true`, false},
		{"Bash", `{"command":"x","Command":"y"}`, `"Command": "y"`, false},
		{"Bash", `{"description":"no command"}`, "no command", false},
		{"Edit", `{"file_path":"/w/a","old_string":"one\n+ two","new_string":"one\n","replace_all":false}`, "/w/a\n- one\n- + two\n+ one\n+ ", true},
		{"Edit", `{"file_path":"/w/a\nb","old_string":"","new_string":"x","replace_all":true}`, `"/w/a\nb"` + "\n(every place where this text is)\n+ x", true},
		{"Write", `{"file_path":"/w/a","content":"x"}`, "/w/a\n(the whole file will be:)\n+ x", true},
		{"Write", `{"file_path":"/w/a","content":""}`, "/w/a\n(the whole file will be empty)", true},
		{"mcp__db__drop", `{"table":"users"}`, "{\n  \"table\": \"users\"\n}", true},
		{"Read", `{"file_path":"/etc/hosts"}`, `"/etc/hosts"`, true},
		{"Agent", `{"prompt":"go"}`, `"go"`, false},
		{"Skill", `{"skill":"deploy"}`, `"deploy"`, false},
		{"Bash", `not json`, "", false},
	} {
		text, whole := claudeText(c.tool, json.RawMessage(c.input))
		if whole != c.whole || whole && c.tool != "Read" && text != c.text || !strings.Contains(text, c.text) {
			t.Errorf("%s %s: %q, whole %v", c.tool, c.input, text, whole)
		}
	}
}
