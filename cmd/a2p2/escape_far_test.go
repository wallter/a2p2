package main

import (
	"bytes"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/prompts"
	"github.com/wallter/a2p2/internal/remote"
)

// evil is a text that clears a line, turns the direction of what follows and begins a line of its own.
const evil = "\x1b[2K\u009b2J\u202e\nEVIL"

// fill sets every text in v that is empty to evil, one entry in every list and
// every flag to on.
func fill(v reflect.Value, on bool) {
	switch v.Kind() {
	case reflect.String:
		if v.String() == "" {
			v.SetString(evil)
		}
	case reflect.Bool:
		v.SetBool(on)
	case reflect.Int, reflect.Int64:
		v.SetInt(1)
	case reflect.Pointer:
		if !v.IsNil() {
			fill(v.Elem(), on)
		}
	case reflect.Slice:
		if v.Len() == 0 {
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		}
		for i := range v.Len() {
			fill(v.Index(i), on)
		}
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			return
		}
		for i := range v.NumField() {
			fill(v.Field(i), on)
		}
	}
}

func filled[T any](v T, on bool) T {
	fill(reflect.ValueOf(&v).Elem(), on)
	return v
}

// What another computer answers is printed as its own a2p2 wrote it, or as a
// program that only claims to be one did.
func TestNothingFromAnotherComputerReachesTheTerminalUnescaped(t *testing.T) {
	entries := []localapi.Entry{{}, {Kind: node.EntryRequest}, {Kind: node.EntryRequest, State: node.RequestSent}, {Files: []localapi.EntryFile{{State: node.FileStateNotFetched}}}}
	for _, on := range []bool{false, true} {
		prints := map[string]func(io.Writer){
			"sessions": func(w io.Writer) { printSessions(w, filled(node.LiveSessions{}, on), time.Now()) },
			"the list": func(w io.Writer) {
				var cs []waitsThere
				for _, state := range []string{"", remote.StateReady, remote.StateUnreachable} {
					o := waitsThere{NoPrompts: "off", Mail: &localapi.RemoteMail{Questions: entries}, Prompts: &localapi.PromptsResp{Prompts: make([]prompts.Card, 2)}, Sessions: make([]node.LiveSession, 1)}
					o.Computer = localapi.Computer{ID: strings.Repeat("ab", 32), Why: "off", State: state} // these two are the daemon's
					o.Prompts.Prompts[0].ID = strings.Repeat("G", 26)
					cs = append(cs, o)
				}
				printOverview(w, filled(cs, on))
			},
			"the log": func(w io.Writer) {
				printRemoteLog(w, filled(localapi.RemoteLogResp{Lines: []localapi.RemoteLogLine{{Computer: "beta", About: "bea"}}}, on))
			},
			"history":  func(w io.Writer) { printFar(w, filled(localapi.Entries{Entries: entries}, on), true) },
			"a send":   func(w io.Writer) { printSent(w, w, filled(localapi.SendResp{}, on)) },
			"raw JSON": func(w io.Writer) { _ = writeRaw(w, []byte(`{"a":"`+"\u009b2J\x7f"+`"}`)) },
		}
		for what, print := range prints {
			var out bytes.Buffer
			print(&out)
			if out.Len() == 0 || strings.ContainsAny(out.String(), "\x1b\u009b\x7f\u202e") || strings.Contains(out.String(), "\nEVIL") {
				t.Errorf("%s, flags %v: %q", what, on, out.String())
			}
		}
	}
}

func TestTheJoinPreviewEscapesTheRoomLabel(t *testing.T) {
	t.Parallel()
	pv := localapi.PreviewResp{Room: localapi.JoinRoom{ID: "r_1", Label: "\r\x1b[2K\u202eops\U000E0061\nok"}, Role: "member",
		Admin: "0123456789abcdef", Expires: "2026-11-25T12:00:00Z"}
	got := previewText(pv)
	for _, c := range []string{"\r", "\x1b", "\u202e", "\U000E0061", "\n"} {
		if strings.Contains(got, c) {
			t.Errorf("preview holds a raw %q: %q", c, got)
		}
	}
	if !strings.Contains(got, `Invite to room "\u{d}\u{1b}[2K\u{202e}ops\u{e0061}\u{a}ok" (r_1), as member`) {
		t.Errorf("preview %q", got)
	}
	pv.Room.Label = "équipe 🚀"
	if got := previewText(pv); !strings.Contains(got, `room "équipe 🚀" (r_1)`) {
		t.Errorf("ordinary label: %q", got)
	}
}
