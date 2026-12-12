package localapi

import (
	"fmt"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

// maxQuietNamed is how many quiet machines a sentence names before it
// counts the rest, so that a result stays small at any number of
// addressees.
const maxQuietNamed = 3

// QuietText is the sentence, without its full stop, that the CLI and the
// MCP tools add to a send whose addressees' machines have been quiet for
// node.QuietAfter (D96). A time is given to the minute, in UTC.
func QuietText(ms []QuietMachine) string {
	var names []string
	for _, m := range ms[:min(len(ms), maxQuietNamed)] {
		last := "never"
		if t, err := time.Parse(time.RFC3339, m.LastHeard); err == nil {
			last = "last " + t.UTC().Format("2006-01-02T15:04Z")
		}
		names = append(names, node.EscapeDisplay(m.Machine)+" ("+last+")")
	}
	who := strings.Join(names, ", ")
	if n := len(ms) - maxQuietNamed; n > 0 {
		who += fmt.Sprintf(" and %d more", n)
	}
	return fmt.Sprintf("This machine has had no direct contact for over %d minutes with: %s. Perhaps asleep or offline, so an answer may take long; the message is saved and waits",
		int(node.QuietAfter/time.Minute), who)
}
