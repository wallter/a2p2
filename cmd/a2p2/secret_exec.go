package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const secretChildGrace = 2 * time.Second

var envVarName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type childExit int

func (e childExit) Error() string { return fmt.Sprintf("the command exited with status %d", int(e)) }

func secretExec(c *cmd, args []string) error {
	head, command := args, []string(nil)
	if i := slices.Index(args, "--"); i >= 0 {
		head, command = args[:i], args[i+1:]
	}
	room := c.scopeFlag("room", "room label or id, when the id is not enough")
	envName := c.fs.String("env", "", "the environment variable that receives the secret")
	if err := c.fs.Parse(permute(c.fs, head)); err != nil {
		return errUsage
	}
	switch {
	case c.fs.NArg() != 1 || len(command) == 0:
		return usagef("a2p2 secret exec ID [--room R] --env VAR -- CMD [ARGS...]")
	case !envVarName.MatchString(*envName):
		return usagef("--env names an environment variable: letters, digits and underscores, not starting with a digit")
	}
	me, err := c.who("secret exec", false)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	var r localapi.SecretTakeResp
	if err := cl.Call(c.ctx, "secret_take", localapi.SecretRefReq{Agent: me, Room: *room, Ref: c.fs.Arg(0)}, &r); err != nil {
		return err
	}
	defer clear(r.Data)
	if bytes.IndexByte(r.Data, 0) >= 0 {
		return errSecretNul
	}
	return runScrubbed(c.ctx, command, *envName, r.Data)
}

func runScrubbed(ctx context.Context, command []string, name string, secret []byte) error {
	forms := node.SecretForms(secret)
	defer func() {
		for _, f := range forms {
			clear(f)
		}
	}()
	child := exec.CommandContext(ctx, command[0], command[1:]...)
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { return len(kv) > len(name) && kv[:len(name)+1] == name+"=" })
	child.WaitDelay = secretChildGrace
	child.Env = append(env, name+"="+string(secret))
	out, errw := newScrubber(os.Stdout, forms), newScrubber(os.Stderr, forms)
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, out, errw
	runErr := child.Run()
	cerr := errors.Join(out.Close(), errw.Close())
	clear(child.Env)
	var ee *exec.ExitError
	switch {
	case errors.As(runErr, &ee):
		if code := ee.ExitCode(); code > 0 {
			return childExit(code)
		}
		return childExit(1)
	case runErr != nil:
		return fmt.Errorf("could not start %s: %w", command[0], runErr)
	}
	return cerr
}
