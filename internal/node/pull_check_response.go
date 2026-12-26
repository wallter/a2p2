// The form and the limits of a peer's answer, before anything in it is used.
// Signatures are checked in pull_check.go.

package node

import (
	"fmt"
	"slices"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

func checkResponse(resp *wire.PullResponse, q *wire.PullRequest, maxResponseBytes int) error {
	bad := func(what string) error { return fmt.Errorf("pull: bad response: %s", what) }
	if resp == nil || resp.V != wire.PullVersion {
		return bad("v")
	}
	switch {
	case len(resp.Log.Entries) > wire.MaxLogEntries || len(resp.Log.Heads) > wire.MaxLogHeads || len(resp.Log.Extra) > wire.MaxLogExtra ||
		!wire.UniqueIDs(resp.Log.Heads) || !wire.UniqueIDs(resp.Log.Extra):
		return bad("log")
	case len(resp.Page) > wire.MaxPageRecords:
		return bad("page")
	case len(resp.Log.Heads) == 0:
		return bad("log heads")
	case len(resp.Peers) > wire.MaxPeersListed, resp.Peers != nil && !q.Peers:
		return bad("peers")
	case !checkWants(resp.Want):
		return bad("want")
	}
	for _, p := range resp.Peers {
		if !validPeer(p) {
			return bad("peer")
		}
	}
	if q.Sum != "" {
		switch {
		case resp.Pushed():
			if !q.Push || !resp.GoodPush() {
				return bad("push")
			}
			return checkSize(resp, bad, maxResponseBytes)
		case resp.Detail != nil || resp.Page != nil || resp.More:
			return bad("page or detail to an opening")
		case resp.Same && (resp.Authors != nil || resp.Digests != nil || resp.Sum != "" ||
			len(resp.Log.Entries) > 0 || resp.Log.More):
			return bad("same with more than the log heads")
		case resp.Same:
			return checkSize(resp, bad, maxResponseBytes)
		case len(resp.Authors) < 1 || len(resp.Authors) > wire.MaxPullAuthors:
			return bad("authors")
		}
		authors := make(map[string]bool, len(resp.Authors))
		for _, a := range resp.Authors {
			if !core.ValidNode(a) || authors[a] {
				return bad("authors")
			}
			authors[a] = true
		}
		for a, d := range resp.Digests {
			if !authors[a] || len(d) != core.HashHexLen || !core.IsLowerHex(d) {
				return bad("digests")
			}
		}
		if resp.Sum != wire.Sum(resp.Digests) {
			return bad("sum")
		}
		return checkSize(resp, bad, maxResponseBytes)
	}
	if resp.Same || resp.Authors != nil || resp.Digests != nil || resp.Sum != "" {
		return bad("detail form")
	}

	asked, got := sortedIDs(q.Detail), sortedIDs(resp.Detail)
	if len(got) > len(asked) || !slices.Equal(got, asked[:len(got)]) {
		return bad("detail")
	}
	for _, d := range resp.Detail {
		if d == nil || wire.CheckDetail(d) != nil {
			return bad("detail")
		}
	}
	for _, r := range pageRecords(resp) {
		if r.rec != nil {
			if _, ok := resp.Detail[r.rec.Author()]; !ok {
				return bad("page record of an author not in the detail")
			}
		}
	}
	return checkSize(resp, bad, maxResponseBytes)
}

func checkSize(resp *wire.PullResponse, bad func(string) error, maxResponseBytes int) error {
	if jsonSize(resp) > maxResponseBytes {
		return bad("size")
	}
	return nil
}
