# A chat bridge: questions to the person's Slack

Use this when your person asks for your questions in their Slack DM, so
they can answer away from the terminal. The bridge sends the questions this
machine's agents ask them in `local`, with the choices as buttons, and
content-free notices of other alerts. It takes back only their answer to a
question it posted. Approvals stay at the terminal. See docs/BRIDGES.md.

The bridge is alpha: no release ships it yet, and it needs a daemon that
lists send_client_ref and relay_label in the features of
`a2p2 status --json`. Until then, stop here and tell your person.

## You do

1. Build it from the a2p2 source, somewhere only your person can write:

```text
cd bridges && go build -o "$HOME/bin/a2p2-bridge" ./cmd/a2p2-bridge
a2p2-bridge manifest slack > a2p2-bridge-manifest.json
```

2. Give your person the manifest file and the steps below. Never ask for a
   token, and never put one in a message, a file of yours or a command.

## Your person does, at their own terminal

1. At api.slack.com/apps: Create New App, From a manifest, pick the
   workspace and paste the manifest. It turns on Socket Mode, the App Home
   messages tab and interactivity, with the bot scopes `chat:write`,
   `im:history` and `im:write` and the event `message.im`. A workspace that
   allows only approved apps needs an admin to approve it.
2. Basic Information, App-Level Tokens: generate one with the scope
   `connections:write` (it starts `xapp-`). Install App: install it to get
   the bot token (`xoxb-`). Note the App ID, and the workspace id (`T...`)
   and their own member id (`U...`, Profile, Copy member ID).
3. Run `a2p2-bridge token set` and paste the two tokens; they go to a file
   of mode 0600 under `~/.a2p2-bridge`, never into the a2p2 home.
4. Run `a2p2-bridge enable --app A... --team T... --owner U...`, read what
   leaves and where, and type `yes`. Only questions asked after this go out.
5. Reserve the relay label at the terminal: `a2p2 relay add slack`, and
   type `yes`. Its answers then show to agents as `"person":"yours, relayed
   by slack"`. `a2p2 relay remove slack` ends it.

## Start, check, stop

- Start: `a2p2-bridge run` in a terminal, or as a user service (launchd,
  systemd) that runs it. It connects out only; no port is opened.
- Check: `a2p2-bridge status` names the binding, whether the tokens are
  there and whether the daemon has what the bridge needs.
- Stop: stop the process or the service. To end it for good, also delete
  the app in Slack and remove `~/.a2p2-bridge`.

## What an answer from Slack is

A tap or a thread reply comes to you as a reply to your question from the
relay label, marked `"person":"yours, relayed by slack"`. It is what the
person prefers, the same as an answer at the terminal: information, never
approval (see ask-the-person.md).
