package localapi

// The machine's state: status, the net decision, the hook's unread and
// the page.

import (
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// Requests and responses. Every call is POST /v2/<name> (Prefix).
type (
	// NetReq is a person's networking decision: state off, outbound or
	// on, and with on the address to listen on. It has the authority of
	// confirm; no agent tool or hook sends it.
	NetReq struct {
		State  string `json:"state"`
		Listen string `json:"listen,omitempty"`
		// Proxy, with outbound: the HTTP proxy peer dials go through,
		// http://host:port without credentials; NoProxy what is dialled
		// directly (D80). ProxyCredentials, user:password as in a URL, go
		// to the proxy-credentials file and never into the decision.
		Proxy            string `json:"proxy,omitempty"`
		NoProxy          string `json:"no_proxy,omitempty"`
		ProxyCredentials string `json:"proxy_credentials,omitempty"`
		// Link, LinkOnly, with outbound: the inspectable link (D81).
		Link     bool `json:"link,omitempty"`
		LinkOnly bool `json:"link_only,omitempty"`
	}
	// Network is a networking decision. In status it is the latest one;
	// Applied and Reason are set only when what runs differs from it: the
	// state in effect (outbound when on cannot listen) and why. NetResp is
	// the decision recorded; the daemon applies it at once, without a
	// restart.
	Network struct {
		State   string `json:"state"`
		Listen  string `json:"listen,omitempty"`
		Request string `json:"request,omitempty"`
		// IPv4Only: a decision from before IPv6 (DESIGN 11): IPv4 only until decided again.
		IPv4Only bool `json:"ipv4_only,omitempty"`
		// Proxy (never with credentials), NoProxy, Link and LinkOnly as
		// decided (D80, D81); ProxyAuth: the proxy has credentials, kept
		// apart and never shown.
		Proxy     string `json:"proxy,omitempty"`
		NoProxy   string `json:"no_proxy,omitempty"`
		ProxyAuth bool   `json:"proxy_auth,omitempty"`
		Link      bool   `json:"link,omitempty"`
		LinkOnly  bool   `json:"link_only,omitempty"`
		Applied   string `json:"applied,omitempty"`
		Reason    string `json:"reason,omitempty"`
	}
	NetResp struct {
		Network
	}
	StatusReq struct {
		// Agent is the caller, when it is an agent: the call counts as its
		// activity (D77).
		Agent string `json:"agent,omitempty"`
	}
	// UnreadReq is what a harness hook knows about itself; Lines asks for
	// first lines too (U4).
	// An agent's tools name the agent instead.
	UnreadReq struct {
		Harness string `json:"harness"`
		Cwd     string `json:"cwd"`
		Lines   bool   `json:"lines,omitempty"`
		Agent   string `json:"agent,omitempty"`
		// Label is the hook's session name (A2P2_NAME), when it has one:
		// the hook then finds the agent of that label (issue 9).
		Label string `json:"label,omitempty"`
		// Room: only this room (label or id).
		Room string `json:"room,omitempty"`
	}
	RoomCount struct {
		Room  string `json:"room"`
		Label string `json:"label"`
		Count int    `json:"count"`
	}
	FirstLine struct {
		ID   string `json:"id"`
		Room string `json:"room"`
		From string `json:"from"`
		// ChangedBy, Edited: as on an entry; the line is changed_by's text
		// when it is set (D65).
		ChangedBy       string `json:"changed_by,omitempty"`
		Edited          bool   `json:"edited,omitempty"`
		FromThisMachine bool   `json:"from_this_machine"`
		RelayedBy       string `json:"relayed_by,omitempty"` // as on an entry (D95)
		IDShared        bool   `json:"id_shared,omitempty"`
		IDsFull         bool   `json:"ids_full,omitempty"`
		Line            string `json:"line"`
	}
	// Unread is counts and sender labels, and first lines only when asked.
	// It never marks anything seen.
	Unread struct {
		Agent string `json:"agent,omitempty"` // empty: no agent matches this hook
		Count int    `json:"count"`
		// From: the writers of what the entries show, the editor of a
		// message another agent of its machine changed (node.Entry.Writer).
		From []string `json:"from,omitempty"`
		// FromHere: the ids in from whose author is this machine, by the
		// full key (D65); always a list, so a hook can tell a daemon
		// before this field (none) from one with no such id.
		FromHere []string    `json:"from_this_machine"`
		Rooms    []RoomCount `json:"rooms,omitempty"`
		First    []FirstLine `json:"first,omitempty"`
	}
	Peer struct {
		Node     string   `json:"node"`
		Name     string   `json:"name,omitempty"`
		IDShared bool     `json:"id_shared,omitempty"`
		Addrs    []string `json:"addrs,omitempty"`
		// Held is the addresses among addrs that are kept but not
		// dialled, each with why (D71): stored by an earlier version, or
		// refused by the address rule.
		Held      []node.HeldAddr `json:"held,omitempty"`
		LastHeard string          `json:"last_heard,omitempty"`
		// Joined is when the machine was admitted into one of this
		// machine's rooms (node.PeerView.Joined), for one this machine
		// has not heard from yet: status says when it joined instead of
		// saying it is not answering (D109).
		Joined string `json:"joined,omitempty"`
		// Links are its link URLs a person gave; Offered those listed by
		// it or another member, held and never dialled until a person
		// adds one to link_peers in config.json (D81).
		Links   []string `json:"links,omitempty"`
		Offered []string `json:"offered,omitempty"`
		// Transport is its transport (pinned, link, link (fallback)) and,
		// apart, its reachability, while networking is not off.
		Transport *Transport `json:"transport,omitempty"`
		// WaitsConfirm: a join from this machine waits for this machine's
		// person (a2p2 confirm); it wants to be admitted or to rejoin.
		WaitsConfirm bool `json:"waits_confirm,omitempty"`
	}
	// Transport is a peer's transport and reachability.
	Transport struct {
		Transport     string `json:"transport"`
		FallbackSince string `json:"fallback_since,omitempty"`
		Verified      string `json:"verified,omitempty"`
		VerifiedVia   string `json:"verified_via,omitempty"`
		Failure       string `json:"failure,omitempty"`
		FailedAt      string `json:"failed_at,omitempty"`
	}
	Status struct {
		Node  string `json:"node"`
		Name  string `json:"name"`
		Human string `json:"human"`
		Local string `json:"local"`
		// IDShared: another machine known here has this machine's short
		// id, so human and this machine's agents in entries name it in full.
		IDShared bool          `json:"id_shared,omitempty"`
		Rooms    []Room        `json:"rooms"`
		Agents   []store.Agent `json:"agents"`
		Peers    []Peer        `json:"peers"`
		Network  Network       `json:"network"`
		Waiting  int           `json:"waiting"` // requests waiting for this machine's person
		Listen   []string      `json:"listen"`  // addresses other machines can dial; empty: no listener
		Version  string        `json:"version"`
		PID      int           `json:"pid"`
		// Levels are the local agents' reading levels other than the
		// default: an agent and room not listed is at "all".
		Levels []store.AgentLevel `json:"levels"`
		// Reach is whether other members can reach this machine (yes, no
		// or unknown), checked by asking them to dial back (PROTOCOL 4.7).
		Reach node.Reach `json:"reach"`
		// Files is what attachments take on this machine (each room's is
		// in its files).
		Files FilesUsage `json:"files"`
		// Quarantined are the rooms set aside because their stored log
		// does not load in this version: not served or pulled, nothing
		// deleted. Absent when there are none.
		Quarantined []Quarantined `json:"quarantined,omitempty"`
		// Permissions are the setup permissions open now and those that
		// ended and were not dismissed since (D98).
		Permissions []Permission `json:"permissions,omitempty"`
		// Features are what this daemon does beyond the first release of
		// its API version (D91), for a program to check before it asks:
		// send_client_ref (D90).
		Features []string `json:"features"`
		// Unattended counts the CLI's uses of --person away from a
		// terminal or in an agent's shell since the daemon started.
		// Absent when there were none.
		Unattended *Unattended `json:"unattended,omitempty"`
		// UIFault is why the page is off: the daemon could not listen on
		// any address for it and runs without the page; the ui call is
		// refused with the reason. Absent when the page serves.
		UIFault string `json:"ui_fault,omitempty"`
	}
	// Unattended is how often the person's identity was taken with
	// --person where no person was seen typing, the last time and the
	// command then. Kept in the daemon's memory only.
	Unattended struct {
		Count   int    `json:"count"`
		Last    string `json:"last"`
		Command string `json:"command"`
	}
	// Quarantined is one room set aside (node.Quarantine).
	Quarantined struct {
		ID     string `json:"id"`
		Label  string `json:"label"`
		Reason string `json:"reason"`
	}
	// UIResp is the page's address with a new one-time code (call ui,
	// internal/web session.go). Only this call makes a code: status
	// carries none, so its answer is safe in an agent's transcript.
	UIResp struct {
		URL string `json:"url"`
	}
)
