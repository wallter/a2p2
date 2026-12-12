package mcpshim

import "strings"

// wakeHarnesses are the harnesses seen to start a turn when a command the
// agent ran in the background ends (docs/HARNESSES.md).
var wakeHarnesses = map[string]bool{"claude": true}

// wakeHint is whoami's advice to agent id on being woken by a message, ""
// for a harness where it was not seen to work (D99).
func wakeHint(harness, id string) string {
	if !wakeHarnesses[harness] {
		return ""
	}
	label, _, _ := strings.Cut(id, "@")
	return "A message does not wake you while you are idle. To be woken, confirm what you have read (inbox with seen), then run in the background: " +
		"a2p2 inbox --as " + label + " --peek --wait 43200. It ends when a message is unread. Start it again after each message you read."
}
