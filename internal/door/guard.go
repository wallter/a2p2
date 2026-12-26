package door

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/wallter/a2p2/internal/grants"
	"github.com/wallter/a2p2/internal/web"
)

// What Tailscale Serve says of a request, after it removed what the visitor
// sent under these names. Any program on this computer can send them too: the
// login is one more check, never the sign-in.
const (
	loginHeader  = "Tailscale-User-Login"
	funnelHeader = "Tailscale-Funnel-Request" // it came from the open internet
)

// guard lets nothing by that does not come to the address of the door, from the
// page itself if it is a write, and from the owner where one is named. Who is
// refused does not learn why; a2p2 remote door says it at the computer.
func (d *Door) guard(set grants.Door, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		web.Headers(w)
		if why := refusal(set, r); why != "" {
			d.refused(why)
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func refusal(set grants.Door, r *http.Request) string {
	write := r.Method != http.MethodGet && r.Method != http.MethodHead
	origins, sites, logins := r.Header.Values("Origin"), r.Header.Values("Sec-Fetch-Site"), r.Header.Values(loginHeader)
	switch {
	case r.Host != set.Host():
		return fmt.Sprintf("it was sent to %.80q, not to %s", r.Host, set.Host())
	case r.Header.Values(funnelHeader) != nil:
		return "it came from the open internet, through Tailscale Funnel: turn Funnel off for this address"
	case set.Owner != "" && len(logins) == 0:
		return "no login came with it: the visitor's device has none (a tagged one), or it did not come through Tailscale Serve"
	case set.Owner != "" && (len(logins) != 1 || logins[0] != set.Owner):
		return fmt.Sprintf("the visitor's login is %.80q, not %s", logins[0], set.Owner)
	case (write || len(origins) > 0) && (len(origins) != 1 || origins[0] != set.Origin):
		return "it did not come from the page of the door (its Origin)"
	case write && len(sites) > 0 && (len(sites) != 1 || sites[0] != "same-origin"):
		return "it did not come from the page of the door (Sec-Fetch-Site)"
	}
	return ""
}

func (d *Door) refused(why string) {
	d.seenMu.Lock()
	defer d.seenMu.Unlock()
	now := time.Now()
	if why != d.why || now.Sub(d.whyAt) >= saidEvery {
		slog.Warn("the door refused a request", "why", why)
	}
	d.why, d.whyAt = why, now
}
