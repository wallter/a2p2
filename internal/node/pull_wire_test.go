package node

import (
	"fmt"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/wire"
)

var (
	wRoom = "r_" + strings.Repeat("ab", 16)
	wSum  = strings.Repeat("0", 96)
	wHead = strings.Repeat("1", 64)
	wNode = strings.Repeat("c", 64)
)

func openingBody(extra string) string {
	return fmt.Sprintf(`{"v":3,"room":%q,"sum":%q,"log":{"heads":[%q]}%s}`, wRoom, wSum, wHead, extra)
}

func detailBody(stream string, extra string) string {
	return fmt.Sprintf(`{"v":3,"room":%q,"snap":%q,"detail":{%q:[%s]},"log":{"heads":[%q]}%s}`,
		wRoom, wSum, wNode, stream, wHead, extra)
}

func TestPullRequestsAreCheckedAtEveryLevel(t *testing.T) {
	t.Parallel()
	good := []string{
		openingBody(""),
		openingBody(`,"wait_ms":100,"peers":true`),
		detailBody(`{"e":"0123456789abcdef","c":3,"x":0}`, ""),
		detailBody(`{"e":"0123456789abcdef","c":3,"x":0,"nb":[2,3],"w":[3]}`, ""),
		fmt.Sprintf(`{"v":3,"room":%q,"snap":%q,"detail":{%q:[]},"log":{"heads":[%q]}}`, wRoom, wSum, wNode, wHead),
	}
	for _, b := range good {
		if _, perr := wire.DecodePullRequest([]byte(b)); perr != nil {
			t.Errorf("refused %s: %v", b, perr)
		}
	}
	bad := map[string]string{
		"log.Heads":        fmt.Sprintf(`{"v":3,"room":%q,"sum":%q,"log":{"Heads":[%q]}}`, wRoom, wSum, wHead),
		"x -0":             detailBody(`{"e":"0123456789abcdef","c":3,"x":-0}`, ""),
		"c 3.0":            detailBody(`{"e":"0123456789abcdef","c":3.0,"x":0}`, ""),
		"c 3e0":            detailBody(`{"e":"0123456789abcdef","c":3e0,"x":0}`, ""),
		"empty nb":         detailBody(`{"e":"0123456789abcdef","c":3,"x":0,"nb":[]}`, ""),
		"empty w":          detailBody(`{"e":"0123456789abcdef","c":3,"x":0,"nb":[3],"w":[]}`, ""),
		"repeated w":       detailBody(`{"e":"0123456789abcdef","c":3,"x":0,"nb":[2,3],"w":[3,3]}`, ""),
		"detail E":         detailBody(`{"E":"0123456789abcdef","c":3,"x":0}`, ""),
		"wait_ms continue": detailBody(`{"e":"0123456789abcdef","c":3,"x":0}`, `,"wait_ms":5`),
		"peers continue":   detailBody(`{"e":"0123456789abcdef","c":3,"x":0}`, `,"peers":true`),
		"v -0":             strings.Replace(openingBody(""), `"v":3`, `"v":-0`, 1),
	}
	for name, b := range bad {
		if _, perr := wire.DecodePullRequest([]byte(b)); perr == nil || perr.Status != 400 {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPullResponsesAreCheckedAgainstTheirRequest(t *testing.T) {
	t.Parallel()
	q := &wire.PullRequest{V: wire.PullVersion, Room: wRoom, Sum: wSum, Log: wire.PullLog{Heads: []string{wHead}}}
	asked := *q
	asked.Peers = true
	peer := fmt.Sprintf(`"peers":[{"node":%q,"addrs":["192.0.2.1:7443"],"seen":"2026-04-01T09:00:00.000Z"}]`, wNode)
	cases := []struct {
		name string
		q    *wire.PullRequest
		body string
		ok   bool
	}{
		{"same", q, fmt.Sprintf(`{"v":3,"same":true,"log":{"heads":[%q]}}`, wHead), true},
		{"no heads", q, `{"v":3,"same":true,"log":{"extra":["` + wHead + `"]}}`, false},
		{"log.Heads", q, fmt.Sprintf(`{"v":3,"same":true,"log":{"Heads":[%q]}}`, wHead), false},
		{"peers asked", &asked, fmt.Sprintf(`{"v":3,"same":true,"log":{"heads":[%q]},%s}`, wHead, peer), true},
		{"peers unasked", q, fmt.Sprintf(`{"v":3,"same":true,"log":{"heads":[%q]},%s}`, wHead, peer), false},
		{"peer bad node", &asked, fmt.Sprintf(`{"v":3,"same":true,"log":{"heads":[%q]},"peers":[{"node":"x","addrs":["a:1"]}]}`, wHead), false},
		{"peer no addrs", &asked, fmt.Sprintf(`{"v":3,"same":true,"log":{"heads":[%q]},"peers":[{"node":%q}]}`, wHead, wNode), false},
		{"peer bad seen", &asked, fmt.Sprintf(`{"v":3,"same":true,"log":{"heads":[%q]},"peers":[{"node":%q,"addrs":["a:1"],"seen":"yesterday"}]}`, wHead, wNode), false},
		{"peer Node", &asked, fmt.Sprintf(`{"v":3,"same":true,"log":{"heads":[%q]},"peers":[{"Node":%q,"addrs":["a:1"]}]}`, wHead, wNode), false},
	}
	for _, c := range cases {
		resp, err := wire.DecodePullResponse([]byte(c.body))
		if err == nil {
			err = checkResponse(resp, c.q, wire.MaxResponseBytes)
		}
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}
