package harness

import (
	"os"
	"strconv"

	"github.com/wallter/a2p2/internal/localapi"
)

// sessionVars names what a harness puts into its shells: the ID of the session
// and, for Claude Code, its process. Seen on 2026-12-24 with Claude Code
// 2.1.358, Codex 0.179.0 and agy. The others do not tell their MCP servers the
// session, and have no hooks: there the folder decides.
var sessionVars = map[string]struct{ id, process string }{
	"claude": {"CLAUDE_CODE_SESSION_ID", "CLAUDE_PID"},
	"codex":  {id: "CODEX_SESSION_ID"},
	"agy":    {id: "ANTIGRAVITY_CONVERSATION_ID"},
}

// SessionOf is the session of the harness name that this process runs in. id is
// what a hook got on stdin, or "". A shell inside two harnesses, such as Codex
// started by Claude Code, cannot tell which one runs it, so it has none.
func SessionOf(name, id string, getenv func(string) string) localapi.Session {
	vars, ok := sessionVars[name]
	if !ok {
		return localapi.Session{}
	}
	if id == "" {
		id = getenv(vars.id)
		for other, v := range sessionVars {
			if other != name && getenv(v.id) != "" {
				return localapi.Session{}
			}
		}
	}
	return sessionIn(name, id, getenv(vars.process))
}

// ServerSession is the session that started this MCP server. Claude Code runs
// it as a child and gives it the session's first ID only, so the process tells
// of a later one. Codex puts the session into each call instead.
func ServerSession(name string) localapi.Session {
	if name != "claude" {
		return localapi.Session{}
	}
	return sessionIn(name, os.Getenv(sessionVars[name].id), strconv.Itoa(os.Getppid()))
}

func sessionIn(name, id, process string) localapi.Session {
	if id == "" {
		return localapi.Session{}
	}
	s := localapi.Session{ID: name + ":" + id, Shared: toolsKnowSession(name)}
	if process != "" {
		s.Process = name + ":" + process
	}
	return s
}

// toolsKnowSession: the harness's MCP server learns which session calls.
func toolsKnowSession(name string) bool { return name == "claude" || name == "codex" }
