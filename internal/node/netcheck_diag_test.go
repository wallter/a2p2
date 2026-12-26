package node

import (
	"context"
	"net/netip"
	"runtime"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

type answerProber map[string]wire.AddrCheck

func (f answerProber) Probe(_ context.Context, node, addr string) wire.AddrCheck {
	r, ok := f[node+" "+addr]
	if !ok {
		panic("probed " + addr + " unexpectedly")
	}
	r.Addr = addr
	return r
}

func TestMemberNetCheckClosesWithTheInterceptedAndOnLinkAdvice(t *testing.T) {
	t.Parallel()
	a, b, _, _, _ := dialBackRoom(t)
	addr := "198.51.100.2:7423"
	for _, c := range []struct {
		name string
		got  wire.AddrCheck
		want string
	}{
		{"intercepted", wire.AddrCheck{Result: wire.ProbeIntercepted, Issuer: "Example Corp CA", Detail: wire.InterceptedDetail("Example Corp CA")},
			"No member could be reached. " + InterceptedAdvice(addr, "Example Corp CA", true, true)},
		{"on a network this machine is attached to", wire.AddrCheck{Result: wire.ProbeUnreachable, OnLink: true, Detail: "connect: no route to host"},
			"No member could be reached. " + OnLinkAdviceFor(runtime.GOOS)},
		{"unreachable elsewhere", wire.AddrCheck{Result: wire.ProbeUnreachable, Detail: "connect: no route to host"},
			"No member could be reached from here: check that at least one member is running with networking on"},
	} {
		t.Run(c.name, func(t *testing.T) {
			book := addrbook.NewBook()
			book.Replace(b.id, []string{addr}, *a.clock)
			s, err := OpenSurface(context.Background(), a.m, a.r, SurfaceOpts{Name: "a", Book: book,
				Addrs:   func() []string { return []string{"198.51.100.1:7423"} },
				Network: Network{State: NetworkOn, Listen: "0.0.0.0:7423"}, Probe: answerProber{b.id + " " + addr: c.got}})
			if err != nil {
				t.Fatal(err)
			}
			nc, err := s.NetCheck(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(nc.Advice, c.want) {
				t.Fatalf("advice %q, want it to start %q", nc.Advice, c.want)
			}
		})
	}
	if !strings.Contains(InterceptedAdvice(addr, "X", true, true), `"X" (a name anyone can write)`) ||
		strings.Contains(InterceptedAdvice(addr, "X", true, true), "Options") ||
		!strings.Contains(InterceptedAdvice(addr, "X", true, false), "exempt from inspection") {
		t.Fatal("the short and the full advice differ by the options only")
	}
}

func TestOnLinkPermissionAdviceOnlyOnMacOS(t *testing.T) {
	t.Parallel()
	got := OnLinkAdviceFor("darwin")
	restart, settings := strings.Index(got, "run a2p2 stop"), strings.Index(got, "System Settings > Privacy & Security > Local Network")
	if !strings.Contains(got, "app that started a2p2, which may be an editor") || restart < 0 || settings < restart || !strings.Contains(got, "VPN") {
		t.Errorf("macOS advice: %q", got)
	}
	for _, platform := range []string{"linux", "windows", "freebsd"} {
		if got := OnLinkAdviceFor(platform); got != OnLinkAdvice {
			t.Errorf("%s advice changed: %q", platform, got)
		}
	}
}

func TestNetCheckNamesTheRoomWithNoMemberReachedWhenTwoRoomsShareAName(t *testing.T) {
	t.Parallel()
	a, b, c, _, _ := dialBackRoom(t)
	room2 := a.create("team")
	a.change(room2, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	book := addrbook.NewBook()
	book.Replace(b.id, []string{"198.51.100.2:7423"}, *a.clock)
	book.Replace(c.id, []string{"198.51.100.3:7423"}, *a.clock)
	pr := fakeProber{
		b.id + " 198.51.100.2:7423": wire.ProbeReached,
		c.id + " 198.51.100.3:7423": wire.ProbeRefused,
	}
	s, err := OpenSurface(context.Background(), a.m, a.r, SurfaceOpts{Name: "a", Book: book, Probe: pr,
		Network: Network{State: NetworkOutbound}})
	if err != nil {
		t.Fatal(err)
	}
	nc, err := s.NetCheck(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(nc.Members) != 2 {
		t.Fatalf("members %+v", nc.Members)
	}
	reached, cut, other := 0, "", ""
	for _, m := range nc.Members {

		if !strings.HasPrefix(m.RoomLabel, "team#") {
			t.Fatalf("room label %q, want team#...", m.RoomLabel)
		}
		if m.Reached {
			reached++
			other = m.RoomLabel
		} else {
			cut = m.RoomLabel
		}
	}
	if reached != 1 {
		t.Fatalf("one member of each room reached: %+v", nc.Members)
	}

	if !strings.Contains(nc.Advice, "none in "+cut) || strings.Contains(nc.Advice, other) {
		t.Fatalf("advice %q does not name the room in which no member was reached", nc.Advice)
	}
}

func TestNetCheckProbesMembersOnlyWhereThePullsWouldDial(t *testing.T) {
	t.Parallel()
	a, b, c, _, _ := dialBackRoom(t)
	var room string
	a.r.mu.Lock()
	for id := range a.r.rooms {
		if id != localRoomID(a.id) {
			room = id
		}
	}
	a.r.mu.Unlock()
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	// As stored rows: an address that was never given to this machine, as a store of an older run can hold.
	if err := a.m.st.SetPeerAddrs(t.Context(), b.id, []store.PeerAddr{
		{Node: b.id, Addr: "hub.example:7423", Source: store.AddrPeer, Seen: *a.clock},
		{Node: b.id, Addr: "127.0.0.1:6379", Source: store.AddrSelf, Seen: *a.clock},
	}); err != nil {
		t.Fatal(err)
	}
	book, err := addrbook.LoadBook(t.Context(), a.m.st)
	if err != nil {
		t.Fatal(err)
	}
	book.Learn(c.id, []string{"127.0.0.1:7424"}, *a.clock)
	lookups := 0
	pr := answerProber{
		b.id + " 192.168.1.9:7423": {Result: wire.ProbeReached},
		c.id + " 127.0.0.1:7424":   {Result: wire.ProbeReached},
	}
	s, err := OpenSurface(context.Background(), a.m, a.r, SurfaceOpts{Name: "a", Book: book, Probe: pr,
		Network: Network{State: NetworkOutbound},
		Resolve: func(context.Context, string) ([]netip.Addr, error) {
			lookups++
			return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.168.1.9")}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	nc, err := s.NetCheck(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]wire.AddrCheck{}
	for _, m := range nc.Members {
		if !m.Reached {
			t.Errorf("%s not reached", m.Name)
		}
		for _, ac := range m.Addrs {
			got[ac.Addr] = ac
		}
	}
	if r := got["127.0.0.1:6379"]; r.Result != wire.ProbeNotTried || !strings.Contains(r.Detail, "loopback") {
		t.Errorf("a refused stored address: %+v", r)
	}
	if r := got["hub.example:7423"]; r.Result != wire.ProbeReached || !strings.Contains(r.Detail, "192.168.1.9") {
		t.Errorf("a name: %+v", r)
	}
	if r := got["127.0.0.1:7424"]; r.Result != wire.ProbeReached {
		t.Errorf("an invite's address: %+v", r)
	}
	if lookups != 1 {
		t.Errorf("%d lookups, want 1", lookups)
	}
}
