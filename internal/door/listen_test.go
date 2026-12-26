package door

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/grants"
)

func TestTheDoorIsOffUntilSetAndRemembersItsPort(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	if st, err := e.d.Status(t.Context()); err != nil || st.On || st.Listen != "" {
		t.Fatalf("%+v %v", st, err)
	}
	set, _ := grants.CheckDoor(origin, owner)
	set.Port = busy.Addr().(*net.TCPAddr).Port
	if err := e.d.Set(t.Context(), set); err != nil {
		t.Fatal(err)
	}
	st, err := e.d.Status(t.Context())
	if err != nil || !st.On || st.Fault != "" || st.Listen == busy.Addr().String() {
		t.Fatalf("%+v %v", st, err)
	}
	get := func() (int, error) {
		r, _ := http.NewRequest("GET", "http://"+st.Listen+"/", nil)
		r.Host = "box.example.ts.net"
		r.Header.Set(loginHeader, owner)
		res, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			return 0, err
		}
		res.Body.Close()
		return res.StatusCode, nil
	}
	if c, err := get(); c != 200 || err != nil {
		t.Fatalf("open: %d %v", c, err)
	}
	if kept, err := e.s.Grants().LoadDoor(t.Context()); err != nil || kept.Origin != origin || kept.Owner != owner || !strings.HasSuffix(st.Listen, ":"+strconv.Itoa(kept.Port)) {
		t.Errorf("remembered %+v %v, open at %s", kept, err, st.Listen)
	}
	set.Port = grants.DefaultDoorPort
	if err := e.d.Set(t.Context(), set); err != nil || address(e.d.set.Port) != st.Listen {
		t.Errorf("set again, the port moved to %d: %v", e.d.set.Port, err)
	}
	code := e.phone().ask(true).Code
	if err := e.d.Set(t.Context(), grants.Door{}); err != nil {
		t.Fatal(err)
	}
	if _, err := get(); err == nil {
		t.Error("closed, and it answers")
	}
	if _, _, err := e.allow(code, "see"); err == nil {
		t.Error("a code counts after the door was closed")
	}
	if kept, err := e.s.Grants().LoadDoor(t.Context()); err != nil || kept.On {
		t.Errorf("off is not remembered: %+v %v", kept, err)
	}
}

func TestADoorLeftOnSaysAtOnceThatItsPortIsTaken(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	set, _ := grants.CheckDoor(origin, owner)
	set.Port = busy.Addr().(*net.TCPAddr).Port
	if err := e.s.Grants().SaveDoor(t.Context(), set); err != nil {
		t.Fatal(err)
	}
	e.d.Open()
	if st, err := e.d.Status(t.Context()); err != nil || !st.On || st.Fault == "" || st.Listen != busy.Addr().String() {
		t.Fatalf("%+v %v", st, err)
	}
	// What doctor advises.
	if err := e.d.Set(t.Context(), set); err != nil {
		t.Fatal(err)
	}
	if st, err := e.d.Status(t.Context()); err != nil || st.Fault != "" || st.Listen == busy.Addr().String() {
		t.Fatalf("switched on again: %+v %v", st, err)
	}
}

func TestTheAddressOfTheDoorIsAnHTTPSNameAndTailscaleNeedsAnOwner(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"", "box.example.ts.net", "http://box.example.net", "https://", "https://box.example.net/a", "https://me@box.example.net",
		"https://box.example.net?x", "https://box.example.net:", "https://bo x", "https://b\u00f6x.example"} {
		if d, err := grants.CheckDoor(bad, owner); err == nil {
			t.Errorf("%q gives %+v", bad, d)
		}
	}
	if _, err := grants.CheckDoor(origin, ""); err == nil || !strings.Contains(err.Error(), "--owner") {
		t.Errorf("Tailscale without an owner: %v", err)
	}
	if d, err := grants.CheckDoor(" HTTPS://Box.Example.ts.net:443/ ", owner); err != nil || d.Origin != origin || d.Host() != "box.example.ts.net" {
		t.Errorf("%+v %v", d, err)
	}
}
