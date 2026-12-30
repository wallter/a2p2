package main

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestAgentShellRejectsPersonBeforeAccess(t *testing.T) {
	const uiURL = "http://127.0.0.1:7422/#c=0123456789abcdef"
	d := newDaemonForCLIInfo(t, nil, localapi.Info{Version: "t", UIURL: func() string { return uiURL }})
	for _, sh := range agentShells {
		inShell(t, map[string]string{sh.env: "1"})
		for _, args := range [][]string{
			{"ui", "--print"}, {"remote"}, {"remote", "log"}, {"remote", "door"}, {"remote", "door", "off"},
			{"remote", "sessions", "other"}, {"remote", "history", "other"},
			{"remote", "send", "other", "hello"}, {"history"}, {"wait"}, {"whoami"},
			{"wait", "--as", "bot"}, {"inbox"}, {"join"}, {"level", "--room", "local"},
		} {
			args = append(args, "--person")
			for _, terminal := range []bool{false, true} {
				out, _, err := d.run(t, terminal, "", args[0], args[1:]...)
				if out != "" || errorCode(err) != node.ErrorNotAllowed || !strings.Contains(err.Error(), "--person is refused") || !strings.Contains(err.Error(), sh.env+" is set") {
					t.Errorf("%v with %s terminal=%v: output %q, error %v", args, sh.env, terminal, out, err)
				}
			}
		}
	}
	var st localapi.Status
	if err := d.cl.Call(t.Context(), "status", localapi.Empty{}, &st); err != nil {
		t.Fatal(err)
	}
	if st.Unattended != nil {
		t.Fatal("refused calls counted as unattended use")
	}
}
