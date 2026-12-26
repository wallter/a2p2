package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

func TestOnlyAPersonAtATerminalOpensTheDoorOrLetsADeviceIn(t *testing.T) {
	d := realDaemon(t, "box", false)
	on := []string{"door", "on", "--origin", "https://box.example.net"}
	inShell(t, map[string]string{"CLAUDECODE": "1"})
	for _, c := range [][]string{append([]string{"remote"}, on...), {"remote", "door", "off"}, {"allow", "device"}} {
		if _, _, err := d.run(t, true, "yes\nyes\n", c[0], c[1:]...); err == nil || !strings.Contains(err.Error(), "belongs to an agent") {
			t.Errorf("%v in an agent's shell: %v", c, err)
		}
	}
	inShell(t, nil)
	for _, c := range [][]string{append([]string{"remote"}, on...), append([]string{"remote", "door", "on", "--person"}, on[2:]...), {"remote", "door", "off"}, {"allow", "device"}} {
		if _, _, err := d.run(t, false, "yes\nyes\n", c[0], c[1:]...); !errors.Is(err, errNoTerminal) {
			t.Errorf("%v without a terminal: %v", c, err)
		}
	}
	if _, _, err := d.run(t, true, "no\n", "remote", on...); err == nil {
		t.Error("opened after no")
	}
	for _, args := range [][]string{{"door", "on"}, {"door", "open"}, {"door", "off", "--origin", "https://x"}, {"door", "--owner", "x"}, {"door", "on", "x"}, {"log", "--owner", "x"}} {
		if _, _, err := d.run(t, true, "yes\n", "remote", args...); !errors.Is(err, errUsage) {
			t.Errorf("%v: %v", args, err)
		}
	}
	for _, args := range [][]string{{"device", "--computer", "x"}, {"device", "K7Q-M4X"}, {"device", "--room", "r"}} {
		if _, _, err := d.run(t, true, "yes\n", "allow", args...); !errors.Is(err, errUsage) {
			t.Errorf("allow %v: %v", args, err)
		}
	}
	if out, _, err := d.run(t, false, "", "remote", "door"); err != nil || !strings.Contains(out, "The door is off") {
		t.Errorf("%q %v", out, err)
	}
}

func TestTheDoorFromTheCommandToTheDeviceInTheList(t *testing.T) {
	inShell(t, nil)
	d := realDaemon(t, "box", false)
	out, asked, err := d.run(t, true, "yes\n", "remote", "door", "on", "--origin", "https://box.example.ts.net", "--owner", "me@example.com")
	if err != nil {
		t.Fatal(err)
	}
	st := callOf[localapi.DoorResp](t, d, "remote/door", localapi.DoorReq{})
	for _, w := range []string{"tailscale serve --bg --https=443 http://" + st.Listen + "\n", "a2p2 changes nothing in Tailscale", "a2p2 allow device", "https://box.example.ts.net on the phone"} {
		if !strings.Contains(out, w) {
			t.Errorf("printed without %q:\n%s", w, out)
		}
	}
	if !strings.Contains(asked, "read and write here and on each computer that allows this one") {
		t.Errorf("asked without what opens:\n%s", asked)
	}
	r, _ := http.NewRequest("POST", "http://"+st.Listen+"/api/door", strings.NewReader(`{"new":true}`))
	r.Host = "box.example.ts.net"
	for k, v := range map[string]string{"Origin": "https://box.example.ts.net", "Content-Type": "application/json", "Tailscale-User-Login": "me@example.com", "User-Agent": "Android Chrome"} {
		r.Header.Set(k, v)
	}
	res, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var got struct{ Code string }
	if err := json.NewDecoder(res.Body).Decode(&got); err != nil || got.Code == "" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, _, err := d.run(t, true, "AAA-AAA\nyes\n", "allow", "device"); err == nil || !strings.Contains(err.Error(), "no device waits with this code") {
		t.Errorf("a wrong code: %v", err)
	}
	if _, _, err := d.run(t, true, "\n", "allow", "device"); err == nil {
		t.Error("no code")
	}
	out, asked, err = d.run(t, true, got.Code+"\nyes\n", "allow", "device", "--may", "see", "--for", "30d")
	if err != nil || !strings.Contains(out, "Given (g_") || strings.Contains(asked, "write as you") {
		t.Fatalf("%q %q %v", out, asked, err)
	}
	for _, c := range [][]string{{"allow", "list"}, {"status"}} {
		if out, _, err := d.run(t, false, "", c[0], c[1:]...); err != nil || !strings.Contains(out, "Android, Chrome") {
			t.Errorf("a2p2 %v: %q %v", c, out, err)
		}
	}
	if out, _, err := d.run(t, false, "", "remote", "door"); err != nil || !strings.Contains(out, "Devices signed in: 1") {
		t.Errorf("%q %v", out, err)
	}
	if out, _, err := d.run(t, true, "", "allow", "stop"); err != nil || !strings.Contains(out, "or device can do nothing here any more") {
		t.Errorf("%q %v", out, err)
	}
	if out, _, err := d.run(t, true, "", "remote", "door", "off"); err != nil || !strings.Contains(out, "The door is off") {
		t.Errorf("%q %v", out, err)
	}
}
