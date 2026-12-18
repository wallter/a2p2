package localapi

import (
	"strings"

	"github.com/wallter/a2p2/internal/display"
)

const maxNotSeenNamed = 3

func NotSeenText(ids []string) string {
	shown := make([]string, 0, maxNotSeenNamed)
	for _, id := range ids[:min(len(ids), maxNotSeenNamed)] {
		shown = append(shown, display.EscapeDisplay(id))
	}
	who := strings.Join(shown, ", ")
	if n := len(ids) - maxNotSeenNamed; n > 0 {
		who += " and more"
	}
	return "warning: no message from " + who + " has been seen in this room, so the name may be misspelled or the agent may not exist there yet. " +
		"The message was sent anyway and waits for it. Check a2p2 room list ROOM or a2p2 status"
}
