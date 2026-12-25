package sessions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
		{"Edit", `{"file_path":"/w/a","old_string":"one\n+ two","new_string":"one\n","replace_all":false}`, "/w/a\n- one\n- + two\n+ one\n+ \n", true},
		{"Edit", `{"file_path":"/w/a\nb","old_string":"","new_string":"x","replace_all":true}`, `"/w/a\nb"` + "\n(every place where this text is)\n+ x\n", true},
		{"Write", `{"file_path":"/w/a","content":"x"}`, "/w/a\n(the whole file will be:)\n+ x\n", true},
		{"Write", `{"file_path":"/w/a","content":""}`, "/w/a\n(the whole file will be empty)\n", true},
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

func TestTheTranscriptTellsWhichOfSeveralPromptsWasAnswered(t *testing.T) {
	began := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	line := func(after time.Duration, part string) string {
		return `{"type":"x","timestamp":"` + began.Add(after).Format(time.RFC3339Nano) + `","message":{"content":[` + part + `]}}` + "\n"
	}
	call := func(id, file string) string {
		return `{"type":"tool_use","id":"` + id + `","name":"Read","input":{"file_path":"` + file + `"}}`
	}
	result := func(id string) string { return `{"type":"tool_result","tool_use_id":"` + id + `","content":"text"}` }
	path := filepath.Join(t.TempDir(), "s.jsonl")
	text := "half a line\n" + line(-time.Hour, call("0", "/b")) + line(-time.Hour, result("0")) + // an earlier, equal call
		line(0, call("1", "/a")) + line(0, call("2", "/b")) + line(time.Second, result("1")) + `{"message":{"content":"words"}}`
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	ask := func(file, transcript string) ClaudeAsk {
		return ClaudeAsk{Tool: "Read", Input: json.RawMessage(`{"file_path":"` + file + `","limit":null}`), Transcript: transcript}
	}
	if !settled(ask("/a", path), began) {
		t.Error("the call that has a result counts as open")
	}
	if settled(ask("/b", path), began) {
		t.Error("the call that waits counts as answered")
	}
	for _, unreadable := range []string{"", t.TempDir(), path + ".gone"} {
		if settled(ask("/a", unreadable), began) {
			t.Errorf("%q settles a prompt", unreadable)
		}
	}
}
