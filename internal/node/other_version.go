package node

import (
	"fmt"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/store"
)

// Two machines whose wire versions differ use different paths, and each answers the other's pulls with 404. Without
// this note a person would only see that nothing arrives. It is kept in memory: the next pull that is answered ends it.
// A refusal does not: the rate limit, for one, refuses before it looks at the path.

// OtherVersion is told by the listener that a member asked for a pull of another wire version.
func (x *Exchange) OtherVersion(peer string) {
	if x.book != nil {
		x.book.OtherVersion(peer)
	}
}

func OtherVersionText(name string) string {
	return fmt.Sprintf("No messages pass between this machine and %s: their a2p2 versions do not fit together. "+
		"Update a2p2 on the older one (a2p2 version shows it). Messages wait until then, but a text is deleted "+
		"%d days after it was sent.", display.EscapeDisplay(name), store.Retention/(24*time.Hour))
}
