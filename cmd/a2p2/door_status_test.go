package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"runtime"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestNetOffSaysThatPhonesCanStillUseThisComputer(t *testing.T) {
	inShell(t, nil)
	d := realDaemon(t, "box", false)
	netOff := func() string {
		t.Helper()
		_, said, err := d.run(t, true, "yes\n", "net", "off")
		if err != nil {
			t.Fatal(err)
		}
		return said
	}
	if said := netOff(); strings.Contains(said, "Phones") {
		t.Errorf("the door is off:\n%s", said)
	}
	if _, _, err := d.run(t, true, "yes\n", "remote", "door", "on", "--origin", "https://box.example.net"); err != nil {
		t.Fatal(err)
	}
	if said := netOff(); !strings.Contains(said, "Phones can still use this computer at https://box.example.net; a2p2 remote door off closes that.\n") {
		t.Errorf("the door is on:\n%s", said)
	}
	st := callOf[localapi.Status](t, d, "status", localapi.StatusReq{})
	r, err := http.NewRequest("GET", "http://"+st.Door.Listen+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Host = "box.example.net"
	res, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("the door with networking off: %d", res.StatusCode)
	}
}

func TestStatusAndDoctorSayHowTheDoorIs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("state directory modes are a Unix rule")
	}
	const fault = "listen tcp 127.0.0.1:7424: bind: address already in use"
	var door localapi.DoorResp
	d := newDaemonForCLIInfo(t, nil, localapi.Info{Version: "t", Door: localapi.Door{
		Status: func(context.Context) (localapi.DoorResp, error) { return door, nil }}})
	connectDaemon = func(context.Context, string) (*localapi.Client, error) {
		return nil, errors.New("the test's client is set")
	}
	t.Cleanup(func() { connectDaemon = daemon.Connect })
	ask := func() (line string, inJSON *localapi.StatusDoor, doctor string) {
		t.Helper()
		out, _, err := d.run(t, false, "", "status")
		if err != nil {
			t.Fatal(err)
		}
		for l := range strings.Lines(out) {
			if strings.HasPrefix(l, "door ") {
				line += l
			}
		}
		out, _, err = d.run(t, false, "", "status", "--json")
		var st localapi.Status
		if err != nil || json.Unmarshal([]byte(out), &st) != nil {
			t.Fatalf("%s %v", out, err)
		}
		if strings.Contains(out, "me@example.com") || strings.Contains(out, "said by a stranger") {
			t.Errorf("status --json has more of the door than it needs:\n%s", out)
		}
		c := newCmd(t.Context(), "doctor")
		c.home, c.cl = surfacetest.TempDir(t, "a2p2"), d.cl
		var buf bytes.Buffer
		_ = runDoctor(c, &buf, harness.Options{HomeDir: t.TempDir(), StateDir: t.TempDir(), Binary: "/opt/a2p2",
			LookPath: func(string) (string, error) { return "", errors.New("not on PATH") }})
		if !strings.Contains(buf.String(), "local API") {
			t.Fatalf("doctor did not reach the daemon:\n%s", buf.String())
		}
		return line, st.Door, buf.String()
	}
	door = localapi.DoorResp{Devices: 1}
	if line, inJSON, doctor := ask(); line != "" || inJSON != nil || strings.Contains(doctor, "door") {
		t.Errorf("off: %q %+v\n%s", line, inJSON, doctor)
	}
	door = localapi.DoorResp{On: true, Origin: "https://box.example.ts.net", Owner: "me@example.com", Listen: "127.0.0.1:7424", Devices: 2, Refused: "said by a stranger"}
	line, inJSON, doctor := ask()
	if line != "door     for phones: https://box.example.ts.net, 2 devices signed in\n" || strings.Contains(doctor, "door") {
		t.Errorf("open: %q\n%s", line, doctor)
	}
	if inJSON == nil || *inJSON != (localapi.StatusDoor{Origin: door.Origin, Listen: door.Listen, Devices: 2}) {
		t.Errorf("open: %+v", inJSON)
	}
	door.Fault = fault
	line, inJSON, doctor = ask()
	if !strings.HasSuffix(line, "not open: it cannot listen on 127.0.0.1:7424 ("+fault+")\n") || inJSON == nil || inJSON.Fault != fault {
		t.Errorf("port taken: %q %+v", line, inJSON)
	}
	if !strings.Contains(doctor, "warn  door for phones") || !strings.Contains(doctor, fault) || !strings.Contains(doctor, "fix: stop the program that has the port") {
		t.Errorf("port taken:\n%s", doctor)
	}
}
