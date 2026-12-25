package sessions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/prompts"
)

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
	if !callsOf(ask("/a", path), began).ended() {
		t.Error("the call that has a result counts as open")
	}
	if c := callsOf(ask("/b", path), began); c != (claudeCalls{open: 1}) {
		t.Error("the call that waits counts as answered")
	}
	for _, unreadable := range []string{"", t.TempDir(), path + ".gone"} {
		if callsOf(ask("/a", unreadable), began) != (claudeCalls{}) {
			t.Errorf("%q settles a prompt", unreadable)
		}
	}
}

// Both answer at almost the same time: what is said must be what happened.
func TestTheTranscriptTellsWhoseAnswerCounted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	const call = `{"message":{"content":[{"type":"tool_use","id":"1","name":"Bash","input":{"command":"make"}}]}}` + "\n"
	result := func(more string) string {
		return call + `{"timestamp":"2100-01-01T00:00:00Z",` + more + `,"message":{"content":[{"type":"tool_result","tool_use_id":"1"}]}}`
	}
	for _, c := range []struct {
		text    string
		verdict prompts.Verdict
		want    prompts.Outcome
	}{
		{result(`"permissionDecision":{"source":"hook"}`), prompts.Deny, prompts.Done},
		{result(`"permissionDecision":{"source":"hook"}`), prompts.Once, prompts.Done},
		{result(`"permissionDecision":{"source":"user_temporary"}`), prompts.Deny, prompts.Already},
		{result(`"toolDenialByPerson":true`), prompts.Once, prompts.Already},
		{result(`"another":"format"`), prompts.Deny, prompts.Given},
		{call, prompts.Once, prompts.Done},    // it runs
		{call, prompts.Deny, prompts.Already}, // it runs
		{"", prompts.Deny, prompts.Given},
	} {
		if err := os.WriteFile(path, []byte(c.text), 0o600); err != nil {
			t.Fatal(err)
		}
		synctest.Test(t, func(t *testing.T) {
			a := bash("make")
			a.Transcript = path
			if got := counted(t.Context(), &claudePrompt{ask: a, Prompt: prompts.Prompt{Since: time.Now()}}, c.verdict); got != c.want {
				t.Errorf("%s after %q: %q", c.verdict, c.text, got)
			}
		})
	}
}
