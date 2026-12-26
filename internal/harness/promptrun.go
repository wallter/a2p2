package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/sessions"
)

// hookPrompt asks the daemon for a person's answer to a permission prompt and
// waits while the dialog stands in the session. It prints an answer or nothing:
// without a daemon, after any error, and in a session that shows no dialog, the
// program goes on by itself. It never starts a daemon.
func (r HookRun) hookPrompt(ctx context.Context, cl *localapi.Client) {
	if r.Harness != "claude" || os.Getenv("CLAUDE_CODE_ENTRYPOINT") != "cli" {
		return
	}
	raw, ok := readInput(ctx, r.hookInput(), hookCallFor)
	var in permissionInput
	if !ok || json.Unmarshal(raw, &in) != nil {
		return
	}
	ctx, end := context.WithCancel(ctx)
	defer end()
	go whileParentLives(ctx, end, os.Getppid, parentEvery)
	var out localapi.PromptAskResp
	if cl.Call(ctx, "prompt/ask", sessions.ClaudeAsk{Session: in.Session, Folder: in.Folder, Tool: in.Tool, Input: in.Input,
		SubAgent: in.SubAgent != "", Transcript: in.Transcript, Config: os.Getenv("CLAUDE_CONFIG_DIR")}, &out) != nil || ctx.Err() != nil {
		return
	}
	if answer := promptAnswer(out.Verdict); answer != "" {
		fmt.Fprintln(r.Stdout, answer)
	}
}
