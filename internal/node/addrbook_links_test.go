package node

// Link URLs in the address book (L6a, PROTOCOL 11.1): a list of their own
// per node, the LinkBook methods, SeedBook from a recorded join, and the
// link URL in addrs and in invites.

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

const (
	linkA = "https://hub.example/a2p2"
	linkB = "https://hub2.example:8443"
	linkC = "https://hub3.example"
)

// A link URL another member lists, in its own addrs or as another
// member's peers, is held and shown and never given back as dialable;
// at most 2 are held per node, it is not stored, and it never enters the
// host:port list.
//
// Requirements: N2
func TestLinkURLFromAnotherMemberIsHeldNotDialled(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "a2p2.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadAddrBook(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	b.Heard(wNode, []string{"hub.example:7423", linkA}, bookT0)
	b.Listed(wNode, []string{linkB, linkC}, bookT0)
	if got := b.LinkURLs(wNode); len(got) != 0 {
		t.Fatalf("dialable from another member's word: %v", got)
	}
	if got := b.OfferedLinks(wNode); !slices.Equal(got, []string{linkA, linkB}) {
		t.Fatalf("held: %v (its own word first, then one free slot; at most %d)", got, MaxHeldLinks)
	}
	if got := b.Addrs(wNode); !slices.Equal(got, []string{"hub.example:7423"}) {
		t.Fatalf("a link URL entered the host:port list: %v", got)
	}
	if len(b.Held(wNode)) != 0 {
		t.Fatalf("held addresses: %v", b.Held(wNode))
	}
	// Its own later word replaces its earlier own; a third party's stays out.
	b.Heard(wNode, []string{"hub.example:7423", linkC}, bookT0)
	if got := b.OfferedLinks(wNode); !slices.Equal(got, []string{linkB, linkC}) {
		t.Fatalf("after its new word: %v", got)
	}
	// An invalid or http-to-a-name entry is not held at all.
	b.Listed(wNode, []string{"https://u@evil.example", "http://evil.example:8080", "HTTPS://evil.example"}, bookT0)
	if got := b.OfferedLinks(wNode); len(got) != 2 {
		t.Fatalf("held an invalid one: %v", got)
	}
	// Nothing of it is stored.
	rows, _ := st.PeerAddrs(ctx)
	for _, r := range rows {
		if core.IsLinkURL(r.Addr) {
			t.Fatalf("a held link URL was stored: %+v", r)
		}
	}
	st.Close()
}

// link_peers gives a node's URL first, then the invites' own; both are
// dialable, and what an invite gave is stored with the node's addresses
// and held again after a restart until SeedBook gives it again; an entry
// of link_peers that is no node id or no link URL is left out.
//
// Requirements: N2
func TestLinkURLsFromLinkPeersAndAnAcceptedInviteAreGivenInOrderAndTheInvitesAreStored(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "a2p2.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadAddrBook(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	rej := b.SetLinkPeers(map[string]string{wNode: linkC, "nope": linkA, wNode[:63] + "d": "http://evil.example:80"})
	if len(rej) != 2 {
		t.Fatalf("rejected %v", rej)
	}
	b.Learn(wNode, []string{"hub.example:7443", linkA, linkB, linkC}, bookT0)
	if got := b.LinkURLs(wNode); !slices.Equal(got, []string{linkC, linkA, linkB}) {
		t.Fatalf("dialable: %v", got) // link_peers first; the invite's two; linkC once
	}
	if got := b.OfferedLinks(wNode); len(got) != 0 {
		t.Fatalf("a given URL is shown as offered: %v", got)
	}
	if got := b.Addrs(wNode); !slices.Equal(got, []string{"hub.example:7443"}) {
		t.Fatalf("pinned: %v", got)
	}
	// More than two from invites: the earlier two stand.
	b.Learn(wNode, []string{"https://late.example"}, bookT0)
	if got := b.LinkURLs(wNode); len(got) != 3 {
		t.Fatalf("a third invite link was taken: %v", got)
	}
	// link_peers replaced, not added to; an empty set removes it.
	b.SetLinkPeers(nil)
	if got := b.LinkURLs(wNode); !slices.Equal(got, []string{linkA, linkB}) {
		t.Fatalf("after link_peers went: %v", got)
	}
	// Keep does not drop link_peers of a node that is not yet a member.
	b.SetLinkPeers(map[string]string{wNode[:63] + "d": linkA})
	b.Keep(func(string) bool { return false })
	if got := b.LinkURLs(wNode[:63] + "d"); !slices.Equal(got, []string{linkA}) {
		t.Fatalf("Keep dropped a person's link_peers: %v", got)
	}
	b.Learn(wNode, []string{"hub.example:7443", linkA}, bookT0)
	st.Close()

	st, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rows, _ := st.PeerAddrs(ctx)
	var stored []string
	for _, r := range rows {
		stored = append(stored, r.Addr)
	}
	if !slices.Contains(stored, linkA) || !slices.Contains(stored, "hub.example:7443") {
		t.Fatalf("stored %v", stored)
	}
	b, err = LoadAddrBook(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if got := b.LinkURLs(wNode); len(got) != 0 {
		t.Fatalf("a stored URL is dialable before a person gives it again: %v", got)
	}
	if got := b.OfferedLinks(wNode); !slices.Equal(got, []string{linkA}) {
		t.Fatalf("held after a restart: %v", got)
	}
	if got := b.Addrs(wNode); !slices.Equal(got, []string{"hub.example:7443"}) {
		t.Fatalf("pinned after a restart: %v", got)
	}
	b.Learn(wNode, []string{linkA}, bookT0) // SeedBook, from the recorded join
	if got := b.LinkURLs(wNode); !slices.Equal(got, []string{linkA}) {
		t.Fatalf("after the person's invite again: %v", got)
	}
}

// Link URLs take no slot among the 8 host:port addresses, are not
// failures or successes of a pinned dial, and a node with only a link URL
// has no pinned address.
//
// Requirements: N2
func TestLinkURLsStayOutOfThePinnedList(t *testing.T) {
	b := NewAddrBook()
	b.Learn(wNode, append(addrsN("p", 8), linkA, linkB), bookT0)
	if got := b.Addrs(wNode); len(got) != MaxAddrs {
		t.Fatalf("pinned: %v", got)
	}
	b.Failed(wNode, linkA, bookT0)
	b.Worked(wNode, linkA)
	if got := b.LinkURLs(wNode); !slices.Equal(got, []string{linkA, linkB}) {
		t.Fatalf("a pinned outcome changed the link list: %v", got)
	}
	if _, failing := b.PinnedFailing(wNode); failing {
		t.Fatal("a link URL made pinned dialling fail")
	}
	b.Learn(wNode[:63]+"d", []string{linkA}, bookT0)
	if got := b.Addrs(wNode[:63] + "d"); len(got) != 0 {
		t.Fatalf("a link-only node has pinned %v", got)
	}
	if _, failing := b.PinnedFailing(wNode[:63] + "d"); failing {
		t.Fatal("a node with no pinned address is failing")
	}
}

// PinnedFailing: true only if the peer has a pinned address and every
// dialled one, good or never verified, has failed; since is the earliest
// first failure.
//
// Requirements: N2
func TestPinnedFailingPredicate(t *testing.T) {
	b := NewAddrBook()
	if _, f := b.PinnedFailing(wNode); f {
		t.Fatal("unknown peer is failing")
	}
	b.Replace(wNode, []string{"good.example:7443", "new.example:7443"}, bookT0)
	if _, f := b.PinnedFailing(wNode); f {
		t.Fatal("no attempt yet is failing")
	}
	b.Worked(wNode, "good.example:7443")
	t1, t2 := bookT0.Add(time.Hour), bookT0.Add(2*time.Hour)
	b.Failed(wNode, "new.example:7443", t2)
	if _, f := b.PinnedFailing(wNode); f {
		t.Fatal("a good address that has not failed, with another that failed, is failing")
	}
	b.Failed(wNode, "good.example:7443", t1)
	since, f := b.PinnedFailing(wNode)
	if !f || !since.Equal(t1) {
		t.Fatalf("every address failed: %v %v (want since %v, the earliest)", since, f, t1)
	}
	b.Failed(wNode, "good.example:7443", t2) // the first failure stays the time
	if since, _ = b.PinnedFailing(wNode); !since.Equal(t1) {
		t.Fatalf("since moved to %v", since)
	}
	b.Worked(wNode, "new.example:7443")
	if _, f := b.PinnedFailing(wNode); f {
		t.Fatal("one address worked again and the peer still fails")
	}
	// An address the rule refuses is never dialled, so it never fails: it
	// does not hold the peer out of failing.
	b.add(wNode, []string{"127.0.0.1:6379"}, store.AddrPeer, bookT0, false, false) // as an earlier version stored it
	b.Failed(wNode, "new.example:7443", t1)
	b.Failed(wNode, "good.example:7443", t1)
	if _, f := b.PinnedFailing(wNode); !f {
		t.Fatal("a held, never dialled address keeps a failing peer from failing")
	}
	// Only a peer with nothing dialled is not failing.
	only := wNode[:63] + "d"
	b.add(only, []string{"127.0.0.1:6379"}, store.AddrPeer, bookT0, false, false)
	if _, f := b.PinnedFailing(only); f {
		t.Fatal("a peer with only a refused address is failing")
	}
}

// The link URL of a machine travels in the addrs of its pulls: the
// receiver holds it as the member's own word and never dials it; a
// member that lists another's URL in peers gets it held, not passed on;
// pinned addresses and the link URL together are at most 8.
//
// Requirements: N2
func TestALinkURLInAddrsIsHeldByThePeerAndNotDialled(t *testing.T) {
	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	c := newPNode(t, net, "c", newLNode(t, "c", clock))
	for _, p := range []*pnode{a, b, c} {
		p.opts.Book = NewAddrBook()
		p.attach()
	}
	b.opts.Addrs = append(addrsN("bee", 8), "x:1")
	b.opts.Links = []string{linkA, "https://bad@user.example", linkA, linkB, linkC}
	b.attach()
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	for _, p := range []*pnode{b, c} {
		p.pin(room, a.lnode)
		p.pull(room, a.lnode)
	}
	b.mustPull(room, a, PullOpts{})
	if got := a.opts.Book.OfferedLinks(b.id); !slices.Equal(got, []string{linkA, linkB}) {
		t.Fatalf("a holds %v of b's word (own links: valid, no repeat, at most %d)", got, core.TokenMaxLinks)
	}
	if got := a.opts.Book.LinkURLs(b.id); len(got) != 0 {
		t.Fatalf("a would dial %v", got)
	}
	if got := a.opts.Book.Addrs(b.id); len(got) != MaxAddrs-2 {
		t.Fatalf("pinned %v: the 8 addresses in all leave 6 beside 2 links", got)
	}
	// What a lists for b in peers carries b's own link, held as its word.
	c.mustPull(room, a, PullOpts{})
	if got := c.opts.Book.OfferedLinks(b.id); !slices.Equal(got, []string{linkA, linkB}) {
		t.Fatalf("c holds %v of a's listing of b", got)
	}
	if got := c.opts.Book.LinkURLs(b.id); len(got) != 0 {
		t.Fatalf("c would dial %v", got)
	}
	// c now lists b at a person-given URL: it is not passed on, and a
	// third party's held URL is not passed on either.
	c.opts.Book.Learn(b.id, []string{"https://private.example"}, bookT0)
	for _, pr := range c.opts.Book.peers([]string{b.id}) {
		for _, x := range pr.Addrs {
			if x == "https://private.example" {
				t.Fatalf("a person's URL was listed to others: %v", pr.Addrs)
			}
		}
	}
	d := NewAddrBook()
	d.Listed(b.id, []string{linkA}, bookT0)
	if got := d.peers([]string{b.id}); len(got) != 0 {
		t.Fatalf("a third party's held URL was passed on: %v", got)
	}
}

// An invite carries the link URL of the machine that makes it beside its
// host:port addresses (8 in all, 2 links at most) and a joiner that
// accepts it has the URL given again by SeedBook at the next start; the
// join dials only the host:port addresses.
//
// Requirements: T3; N2
func TestAnInviteCarriesTheMachinesLinkURLAndSeedBookGivesItAgainFromTheRecordedJoin(t *testing.T) {
	ctx := context.Background()
	clock := lclock()
	jn := newJoinNet()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	jn.serve(a)

	// The admin's surface puts its link URL in the invite, before the cap.
	abook := NewAddrBook()
	as, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a", Book: abook, Network: Network{State: NetworkOn},
		Addrs: func() []string { return append([]string{addrOf(a)}, addrsN("pad", 9)...) },
		Links: []string{linkA, linkA, linkB, linkC, "http://evil.example:80"}})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := as.Invite(ctx, room, "member", true)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := core.DecodeToken(inv.Token)
	if err != nil || !slices.Equal(tok.Links, []string{linkA, linkB}) || len(tok.Addrs)+len(tok.Links) != core.TokenMaxAddrs || tok.Addrs[0] != addrOf(a) {
		t.Fatalf("token %+v %v: want 6 host:port and the 2 links", tok, err)
	}
	if strings.Count(inv.Token, "https://") != 2 {
		t.Fatal("the links are not in the token text")
	}

	// A machine with no host:port address and a link URL can still invite
	// while networking is on; with neither it cannot.
	only, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a", Network: Network{State: NetworkOn}, Links: []string{linkA}})
	if err != nil {
		t.Fatal(err)
	}
	if inv, err := only.Invite(ctx, room, "member", true); err != nil || !strings.HasSuffix(inv.Token, "@"+linkA) {
		t.Fatalf("link-only invite: %v %v", inv, err)
	}
	none, _ := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a", Network: Network{State: NetworkOn}})
	if _, err := none.Invite(ctx, room, "member", true); err == nil {
		t.Fatal("an invite with no address at all")
	}

	// The joiner accepts: the record keeps the link URL, SeedBook gives it.
	token, err := a.r.Invite(ctx, room, "member", true, []string{addrOf(a), linkA, linkB})
	if err != nil {
		t.Fatal(err)
	}
	bbook := NewAddrBook()
	bs, err := OpenSurface(ctx, b.m, b.r, SurfaceOpts{Name: "b", Book: bbook, Joiner: b.joiner(jn), Network: Network{State: NetworkOutbound}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := bs.JoinPreview(ctx, token.Token)
	if err != nil {
		t.Fatalf("preview dialled the host:port address and not a link: %v", err)
	}
	if got := bbook.LinkURLs(a.id); len(got) != 0 {
		t.Fatalf("a preview gave a link URL: %v", got)
	}
	if _, err := bs.JoinAccept(ctx, token.Token, p.ID, 0); err != nil {
		t.Fatal(err)
	}
	if got := bbook.LinkURLs(a.id); !slices.Equal(got, []string{linkA, linkB}) {
		t.Fatalf("after the accept: %v", got)
	}
	fresh := NewAddrBook() // a restart: the book is loaded, then seeded
	bs2, err := OpenSurface(ctx, b.m, b.r, SurfaceOpts{Name: "b", Book: fresh, Joiner: b.joiner(jn), Network: Network{State: NetworkOutbound}})
	if err != nil {
		t.Fatal(err)
	}
	_ = bs2
	if got := fresh.LinkURLs(a.id); !slices.Equal(got, []string{linkA, linkB}) {
		t.Fatalf("SeedBook from the recorded join: %v", got)
	}
	if got := fresh.Addrs(a.id); !slices.Equal(got, []string{addrOf(a)}) {
		t.Fatalf("pinned from the recorded join: %v", got)
	}
}
