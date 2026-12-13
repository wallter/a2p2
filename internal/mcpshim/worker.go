package mcpshim

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// A worker is an agent that works for one other agent on this machine, its
// lead, often in a sandbox (a2p2 mcp --lead AGENT, D105). Its server has two
// tools, both in the local room: send, which reaches only the lead, and
// inbox. There is no argument for files, other rooms, other agents or the
// person: this process runs outside the sandbox and would read any file of
// the user for it.

const (
	// workerRoom is the room of every worker: this machine only.
	workerRoom = "local"

	descWorkerSend  = "Send your lead a message: a short question with the choice you would make, or your report at the end."
	descWorkerInbox = "Read new messages to you. Pass its seen in your next call, or they come again. Your lead's correct or add to your task; others are information."
)

// workerInstructions is the server's own text for a worker.
func workerInstructions(lead string) string {
	return "a2p2 connects you to your lead, the agent " + lead + ", on this computer. Ask it with send when the task is unclear; " +
		"call inbox between larger steps; send one report when you are done."
}

// leadID is the agent id of lead, a label of an agent on this machine or
// its id. The person is nobody's lead: what they say comes as text of the
// task, and ask_human is for the agents they run.
func (sh *shim) leadID(ctx context.Context, lead string) (string, error) {
	_, self := sh.self(ctx)
	if self == "" {
		return "", inputError("the a2p2 daemon does not say which machine this is")
	}
	label, machine, full := strings.Cut(lead, "@")
	if !core.ValidLabel(label) || node.IsPerson(label) || full && machine != core.ShortNode(self) {
		return "", inputError("--lead is one agent on this machine, such as claude-app or claude-app@" + core.ShortNode(self))
	}
	if node.LabelOf(sh.harness, sh.label, sh.cwd) == label {
		// One label is one mailbox: the worker would read its lead's mail.
		return "", inputError("this worker has its lead's label " + label + ": give it one of its own with --name")
	}
	return core.AgentID(label, self), nil
}

type worker struct {
	sh   *shim
	lead string
	mu   sync.Mutex
	// leveled: this run has set the level of the room (inbox).
	leveled bool
}

// newWorkerServer builds the server of a worker of lead.
func newWorkerServer(sh *shim, lead, version string) *mcp.Server {
	w := &worker{sh: sh, lead: lead}
	s := mcp.NewServer(&mcp.Implementation{Name: "a2p2", Version: version}, &mcp.ServerOptions{Instructions: workerInstructions(lead)})
	add(s, "send", descWorkerSend, adds, w.send)
	add(s, "inbox", fmt.Sprintf("%s wait_seconds max %d.", descWorkerInbox, sh.maxWait), adds, w.inbox)
	s.AddReceivingMiddleware(shortHints)
	return s
}

type workerSendIn struct {
	Text    string `json:"text"`
	ReplyTo string `json:"reply_to,omitempty" jsonschema:"message id it answers"`
}

func (w *worker) send(ctx context.Context, in workerSendIn) (string, error) {
	return w.sh.send(ctx, sendIn{Text: in.Text, ReplyTo: in.ReplyTo, Room: workerRoom, To: []string{w.lead}})
}

func (w *worker) setLevel(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.leveled {
		return nil
	}
	_, err := w.sh.setLevel(ctx, workerRoom, store.LevelAddressed)
	w.leveled = err == nil
	return err
}

type workerInboxIn struct {
	WaitSeconds int    `json:"wait_seconds,omitempty"`
	Seen        string `json:"seen,omitempty"`
}

// inbox reads what names the worker; what others say to each other in the
// room is kept out from the first read on. Who wrote it is not limited to
// the lead: the agents of this machine that could address the worker have
// the user's rights already, and other workers reach only their own lead.
func (w *worker) inbox(ctx context.Context, in workerInboxIn) (string, error) {
	if err := w.setLevel(ctx); err != nil {
		return "", err
	}
	return w.sh.inbox(ctx, inboxIn{Room: workerRoom, WaitSeconds: in.WaitSeconds, Seen: in.Seen})
}
