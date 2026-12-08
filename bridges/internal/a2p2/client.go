// Package a2p2 is the bridge's thin transport to its daemon's local API:
// JSON over HTTP over the Unix socket in the a2p2 home (PROTOCOL section
// 7). The bridge module cannot import a2p2's internal packages, so the few
// requests and answers it uses are written out here.
//
// The client holds an allow-list of routes (requirement B3) and refuses
// any other route before it dials. A personal bridge runs with its
// person's authority, as any program of theirs does; the list is how it
// limits itself, and the tests hold it to the list.
package a2p2

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Routes is every local-API route the bridge may call, and nothing else.
// The team bridge (phase 2) will add inbox, seen and trace.
var Routes = []string{"register", "alerts", "thread", "send", "status"}

// Forbidden are routes that must never join Routes (B3): a person's
// decisions (confirm, net), membership and room administration, reading
// levels, the person's page (ui) and the daemon's stop.
// TestRouteListHasNoForbiddenRoute checks the two lists against each other.
var Forbidden = []string{"confirm", "net", "net/check", "room/create", "room/invite", "room/invite/short",
	"room/invite/cancel", "room/join", "room/join/short", "room/join/accept", "room/admin", "room/remove",
	"room/leave", "room/files", "level", "stop", "requests", "ui"}

// DaemonRoutes are the routes of the daemon this module was written
// against (internal/localapi at the same commit), for the refusal test.
var DaemonRoutes = []string{"register", "send", "fetch", "room/files", "inbox", "thread", "seen", "ack",
	"history", "level", "trace", "alerts", "requests", "confirm", "room/create", "room/invite",
	"room/invite/short", "room/invite/cancel", "room/join/short", "room/join", "room/join/accept",
	"room/admin", "room/remove", "room/leave", "room/list", "unread", "status", "ui", "stop"}

// ErrRouteRefused is returned for a route outside Routes; nothing is dialed.
var ErrRouteRefused = errors.New("a2p2-bridge: route not on the bridge's allow-list")

// Feature names the bridge needs in status.features.
const (
	// FeatureClientRef is design change C1: send takes client_ref and a
	// repeat with the same ref and request returns the first result with
	// already: true. CORE PENDING: the name is the one the design gives;
	// it is not in a released daemon yet.
	FeatureClientRef = "send_client_ref"
	// FeatureRelay is design change C3: a label reserved at a terminal
	// with `a2p2 relay add`, registered only with harness relay, whose
	// entries are marked as the person's answer relayed. CORE PENDING:
	// the design names no feature string; "relay_label" is assumed here
	// and must match what the core unit ships.
	FeatureRelay = "relay_label"
	// RelayHarness is the harness name a relay label registers with (C3).
	RelayHarness = "relay"
)

// Error is a refusal from the daemon, with its code (node.ErrorCodes).
type Error struct {
	Msg       string `json:"error"`
	Code      string `json:"code"`
	Retryable bool   `json:"retryable"`
}

func (e *Error) Error() string { return e.Msg }

// Retryable reports whether the same call may succeed later: a refusal
// marked retryable, or a daemon that was not reached at all.
func Retryable(err error) bool {
	var e *Error
	if errors.As(err, &e) {
		return e.Retryable
	}
	return err != nil && !errors.Is(err, ErrRouteRefused)
}

// Code is err's refusal code, or "" when the daemon was not reached.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Client calls one daemon's local API.
type Client struct {
	home string
	hc   *http.Client
}

// New returns a client for the daemon of home. It checks the home before
// every dial (CheckHome), as every a2p2 client does.
func New(home string) *Client {
	c := &Client{home: home}
	c.hc = &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				// Dial the path that was checked, not the one given,
				// so a link changed after the check is not followed.
				real, err := CheckHome(home)
				if err != nil {
					return nil, err
				}
				return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(real, "sock"))
			},
		},
		// A redirect would reach a route the list was not asked about.
		CheckRedirect: func(*http.Request, []*http.Request) error { return ErrRouteRefused },
	}
	return c
}

func allowed(route string) bool {
	for _, r := range Routes {
		if r == route {
			return true
		}
	}
	return false
}

// Call posts req to /v2/<route> (the a2p2 local API 2, D91) and decodes
// the answer into resp. A route outside Routes is refused before anything
// is dialed.
func (c *Client) Call(ctx context.Context, route string, req, resp any) error {
	if !allowed(route) {
		return fmt.Errorf("%w: %s", ErrRouteRefused, route)
	}
	var body bytes.Buffer
	if req != nil {
		if err := json.NewEncoder(&body).Encode(req); err != nil {
			return err
		}
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://a2p2/v2/"+route, &body)
	if err != nil {
		return err
	}
	// On Windows the daemon writes a fresh key into its home at each
	// start and refuses a request without it; read it at each call.
	if b, err := os.ReadFile(filepath.Join(c.home, "local.key")); err == nil {
		hr.Header.Set("A2P2-Local-Key", strings.TrimSpace(string(b)))
	}
	res, err := c.hc.Do(hr)
	if err != nil {
		return fmt.Errorf("a2p2 daemon not reachable: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var e Error
		_ = json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&e)
		if e.Msg == "" {
			e.Msg = res.Status
		}
		if e.Code == "" {
			e.Code = "internal"
			if res.StatusCode == http.StatusBadRequest {
				e.Code = "invalid_request"
			}
		}
		return &e
	}
	if resp == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(resp)
}

// Register registers label with the relay harness and returns its agent id.
func (c *Client) Register(ctx context.Context, label string) (string, error) {
	var a struct {
		ID string `json:"id"`
	}
	err := c.Call(ctx, "register", RegisterReq{Harness: RelayHarness, Label: label}, &a)
	return a.ID, err
}

// Alerts returns what waits for the person now (no wait: section 3.4).
func (c *Client) Alerts(ctx context.Context) ([]Alert, error) {
	var r struct {
		Alerts []Alert `json:"alerts"`
	}
	err := c.Call(ctx, "alerts", struct{}{}, &r)
	return r.Alerts, err
}

// Thread returns the thread of message id as agent sees it.
func (c *Client) Thread(ctx context.Context, agent, id string) ([]Entry, error) {
	var r struct {
		Entries []Entry `json:"entries"`
	}
	err := c.Call(ctx, "thread", ThreadReq{Agent: agent, ID: id}, &r)
	return r.Entries, err
}

// Send sends req.
func (c *Client) Send(ctx context.Context, req SendReq) (SendResp, error) {
	var r SendResp
	err := c.Call(ctx, "send", req, &r)
	return r, err
}

// Status returns the daemon's status.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var r Status
	err := c.Call(ctx, "status", struct{}{}, &r)
	return r, err
}

// The requests and answers the bridge uses, as PROTOCOL section 7 gives
// them; fields the bridge does not read are left out.
type (
	RegisterReq struct {
		Harness string `json:"harness"`
		Label   string `json:"label,omitempty"`
	}
	ThreadReq struct {
		Agent string `json:"agent"`
		ID    string `json:"id"`
	}
	// SendReq has no to, thread, choices, replaces or files: the bridge
	// only answers a question, to its asker (B9, B14).
	SendReq struct {
		Agent        string `json:"agent"`
		Text         string `json:"text"`
		ReplyTo      string `json:"reply_to"`
		ReplyVersion string `json:"reply_version,omitempty"`
		// ClientRef is C1's idempotency key. CORE PENDING (C1).
		ClientRef string `json:"client_ref,omitempty"`
	}
	SendResp struct {
		ID string `json:"id"`
		// Already: a send with this client_ref was made before; ID is its
		// message (C1).
		Already bool `json:"already,omitempty"`
	}
	Alert struct {
		Kind  string `json:"kind"`
		ID    string `json:"id"`
		Room  string `json:"room"`
		Since string `json:"since,omitempty"`
		Node  string `json:"node,omitempty"`
	}
	Entry struct {
		Key       string   `json:"key"`
		Version   string   `json:"version,omitempty"`
		Edited    bool     `json:"edited,omitempty"`
		Kind      string   `json:"kind"`
		ID        string   `json:"id"`
		Room      string   `json:"room"`
		RoomLabel string   `json:"room_label"`
		From      string   `json:"from"`
		Here      bool     `json:"from_this_machine"`
		To        []string `json:"to,omitempty"`
		Created   string   `json:"created"`
		Text      string   `json:"text,omitempty"`
		Choices   []string `json:"choices,omitempty"`
	}
	Room struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	}
	Status struct {
		Node     string   `json:"node"`
		Human    string   `json:"human"`
		Local    string   `json:"local"`
		Rooms    []Room   `json:"rooms"`
		Version  string   `json:"version"`
		Features []string `json:"features,omitempty"`
	}
)

// Has reports whether st lists feature f.
func (st Status) Has(f string) bool {
	for _, x := range st.Features {
		if x == f {
			return true
		}
	}
	return false
}
