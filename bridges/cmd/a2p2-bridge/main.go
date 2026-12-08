// Command a2p2-bridge is the personal Slack bridge for a2p2 (docs/BRIDGES.md):
// an agent's questions to its person reach the person's Slack DM, and the
// person's answers come back to the asking agent.
//
//	a2p2-bridge manifest slack     print the Slack app manifest
//	a2p2-bridge token set          read the two Slack tokens at a terminal
//	a2p2-bridge enable --app A... --team T... --owner U...
//	                               show what leaves and where; the person types yes
//	a2p2-bridge run                run in the foreground (a service runs this)
//	a2p2-bridge status             the binding, the tokens' presence, the daemon
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/wallter/a2p2/bridges/internal/a2p2"
	"github.com/wallter/a2p2/bridges/internal/bridge"
	"github.com/wallter/a2p2/bridges/internal/config"
	"github.com/wallter/a2p2/bridges/internal/state"
)

const usage = `usage:
  a2p2-bridge manifest slack     print the Slack app manifest to create the app from
  a2p2-bridge token set          read the bot and app-level tokens at a terminal
  a2p2-bridge enable --app A... --team T... --owner U...
                                 show what leaves and where; the person types yes
  a2p2-bridge run                run the bridge in the foreground
  a2p2-bridge status             the binding, the tokens' presence and the daemon
environment: A2P2_BRIDGE_HOME (default ~/.a2p2-bridge), A2P2_HOME (default ~/.a2p2)
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "a2p2-bridge:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return errors.New("no command")
	}
	home := config.Home()
	switch args[0] {
	case "manifest":
		if len(args) != 2 || args[1] != "slack" {
			return errors.New("usage: a2p2-bridge manifest slack")
		}
		b, _ := json.MarshalIndent(manifest, "", "  ")
		fmt.Println(string(b))
		return nil
	case "token":
		if len(args) != 2 || args[1] != "set" {
			return errors.New("usage: a2p2-bridge token set")
		}
		return tokenSet(home)
	case "enable":
		return enable(home, args[1:])
	case "run":
		return runBridge(home)
	case "status":
		return status(home)
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	}
	return fmt.Errorf("unknown command %q\n%s", args[0], usage)
}

// manifest is the Slack app the person creates (B21, B27): Socket Mode, the
// App Home messages tab, interactivity, and the personal scopes only.
var manifest = map[string]any{
	"display_information": map[string]any{"name": "a2p2 bridge", "description": "Questions from your a2p2 agents, answered from your DM"},
	"features": map[string]any{
		"app_home": map[string]any{"home_tab_enabled": false, "messages_tab_enabled": true, "messages_tab_read_only_enabled": false},
		"bot_user": map[string]any{"display_name": "a2p2", "always_online": false},
	},
	"oauth_config": map[string]any{"scopes": map[string]any{"bot": []string{"chat:write", "im:history", "im:write"}}},
	"settings": map[string]any{
		"event_subscriptions":    map[string]any{"bot_events": []string{"message.im"}},
		"interactivity":          map[string]any{"is_enabled": true},
		"org_deploy_enabled":     false,
		"socket_mode_enabled":    true,
		"token_rotation_enabled": false,
	},
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// tokenSet reads the tokens from a terminal with echo off, so they never
// pass through argv, an agent's prompt or a transcript (B25, 4.5).
func tokenSet(home string) error {
	if !isTerminal(os.Stdin) {
		return errors.New("token set reads from a terminal: the person runs it, not an agent")
	}
	if err := config.Prepare(home); err != nil {
		return err
	}
	if err := config.CheckHome(home); err != nil {
		return err
	}
	in := bufio.NewReader(os.Stdin)
	read := func(prompt string) (string, error) {
		fmt.Fprint(os.Stderr, prompt)
		if err := echo(false); err != nil {
			return "", fmt.Errorf("cannot turn the terminal's echo off, so no token is read: %w", err)
		}
		defer func() { echo(true); fmt.Fprintln(os.Stderr) }()
		s, err := in.ReadString('\n')
		return strings.TrimSpace(s), err
	}
	bot, err := read("Bot token (xoxb-...): ")
	if err != nil {
		return err
	}
	app, err := read("App-level token (xapp-..., connections:write): ")
	if err != nil {
		return err
	}
	if !strings.HasPrefix(bot, "xoxb-") || !strings.HasPrefix(app, "xapp-") {
		return errors.New("the bot token starts xoxb- and the app-level token xapp-; nothing was saved")
	}
	if err := config.SaveSecrets(home, config.Secrets{BotToken: bot, AppToken: app}); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "saved to", filepath.Join(home, "secrets", "slack.json"), "(mode 0600)")
	return nil
}

func echo(on bool) error {
	arg := "-echo"
	if on {
		arg = "echo"
	}
	c := exec.Command("stty", arg)
	c.Stdin = os.Stdin
	return c.Run()
}

// enable writes the binding after the person, at a terminal, has read what
// leaves and where and typed yes (section 7).
func enable(home string, args []string) error {
	fs := flag.NewFlagSet("enable", flag.ContinueOnError)
	app := fs.String("app", "", "the Slack app id (A...)")
	team := fs.String("team", "", "the Slack workspace id (T...)")
	owner := fs.String("owner", "", "your Slack member id (U...): the only person whose answers count")
	a2home := fs.String("a2p2-home", "", "the a2p2 home (default $A2P2_HOME or ~/.a2p2)")
	label := fs.String("label", "slack", "the relay label reserved with a2p2 relay add")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !isTerminal(os.Stdin) {
		return errors.New("enable needs the person at a terminal")
	}
	if err := config.Prepare(home); err != nil {
		return err
	}
	if err := config.CheckHome(home); err != nil {
		return err
	}
	c, _ := config.Load(home)
	c.Slack = config.Slack{AppID: *app, TeamID: *team, Owner: *owner}
	c.A2P2Home, c.Label = *a2home, *label
	c.EnabledAt = time.Now().UTC()
	if err := c.Check(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, `This bridge will, from now on:
  - send to your Slack DM from app %s in workspace %s the text and choices
    of questions this machine's agents ask you in room local;
  - send content-free notices of other questions, requests and alerts;
  - send back, as a reply to the asking agent only, a choice you tap or
    text you write in a question's thread, from member %s only.
Nothing else leaves, and nothing else comes in. Older questions are not sent.
Type yes to enable: `, *app, *team, *owner)
	s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	if strings.TrimSpace(s) != "yes" {
		return errors.New("not enabled")
	}
	if err := config.Save(home, c); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "enabled; reserve the relay label too: a2p2 relay add", c.LabelOrDefault())
	return nil
}

func runBridge(home string) error {
	if err := a2p2.CheckPrivateDir(home); err != nil {
		return fmt.Errorf("bridge home: %w", err)
	}
	unlock, err := lock(filepath.Join(home, "lock"))
	if err != nil {
		return err
	}
	defer unlock()
	c, err := config.Load(home)
	if err != nil {
		return fmt.Errorf("%w (run a2p2-bridge enable)", err)
	}
	if err := c.Check(); err != nil {
		return err
	}
	sec, err := config.LoadSecrets(home)
	if err != nil {
		return err
	}
	st, err := state.Open(filepath.Join(home, "state.jsonl"), nil)
	if err != nil {
		return err
	}
	defer st.Close()
	// State is never replayed under another binding: a post the old
	// binding left unsettled must not reach a new owner's DM.
	if st.Binding == "" {
		if err := st.Put(state.Row{Binding: c.BindingKey()}); err != nil {
			return err
		}
	} else if st.Binding != c.BindingKey() {
		return fmt.Errorf("state.jsonl belongs to another binding (%s); move it aside to start this one fresh", st.Binding)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	e := bridge.New(bridge.Options{Config: c, Secrets: sec, State: st, A2P2: a2p2.New(c.A2P2HomeOrDefault()), Log: log})
	log.Info("a2p2-bridge running", "a2p2_home", c.A2P2HomeOrDefault(), "label", c.LabelOrDefault())
	err = e.Run(ctx)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func status(home string) error {
	c, err := config.Load(home)
	if err != nil {
		fmt.Println("binding: none (run a2p2-bridge enable)")
	} else {
		fmt.Printf("binding: app %s, workspace %s, owner %s, enabled %s\n", c.Slack.AppID, c.Slack.TeamID, c.Slack.Owner, c.EnabledAt.Format(time.RFC3339))
	}
	if _, err := config.LoadSecrets(home); err != nil {
		fmt.Println("tokens:", err)
	} else {
		fmt.Println("tokens: present (secrets/slack.json, mode 0600)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := a2p2.New(c.A2P2HomeOrDefault()).Status(ctx)
	if err != nil {
		fmt.Println("daemon:", err)
		return nil
	}
	fmt.Printf("daemon: %s; send client_ref (C1): %v; relay labels (C3): %v\n", st.Version,
		st.Has(a2p2.FeatureClientRef), st.Has(a2p2.FeatureRelay))
	return nil
}
