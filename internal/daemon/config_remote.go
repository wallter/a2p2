package daemon

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/grants"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/remote"
)

// RemoteEntry gives a computer what a2p2 allow remote gives, for a computer
// that a script sets up. It is read when the daemon starts.
type RemoteEntry struct {
	Computer string   `json:"computer"` // full id
	May      []string `json:"may"`
	Until    string   `json:"until"` // the last day, in UTC
}

// remoteGrants checks the entries. One whose date is over is no fault: a daemon
// must not stop working on that day.
func remoteGrants(entries []RemoteEntry) ([]grants.Entry, error) {
	var out []grants.Entry
	named := map[string]bool{}
	for i, e := range entries {
		bad := func(format string, a ...any) error {
			return fmt.Errorf(`config.json: entry %d of "remote": %s`, i+1, fmt.Sprintf(format, a...))
		}
		id := strings.ToLower(strings.Join(strings.Fields(e.Computer), ""))
		switch {
		case !core.ValidNode(id):
			return nil, bad(`"computer" must be the other computer's full id; a2p2 status --fingerprint there shows it`)
		case named[id]:
			return nil, bad("this computer is listed twice; keep one entry")
		}
		named[id] = true
		may, err := remote.ParseRights(e.May)
		if err != nil {
			return nil, bad(`"may": %v`, err)
		}
		day, err := time.Parse(time.DateOnly, e.Until)
		if err != nil {
			return nil, bad(`"until" must be a date such as "2027-03-31" (found %.40q)`, e.Until)
		}
		out = append(out, grants.Entry{Computer: id, May: may, Until: day.AddDate(0, 0, 1)})
	}
	return out, nil
}

func (r *run) useRemoteEntries(ctx context.Context, s *node.Surface) error {
	entries, err := remoteGrants(r.cfg.Remote)
	if err != nil {
		return err
	}
	err = s.Grants().UseConfig(ctx, entries)
	if _, ok := node.AsUserError(err); ok {
		return fmt.Errorf(`config.json: "remote": %w`, err)
	}
	return err
}
