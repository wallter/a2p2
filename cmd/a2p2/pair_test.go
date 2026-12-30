package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/wire"
)

func TestAllowPairNeedsThePersonAndSendsTheShownOffer(t *testing.T) {
	const terms = "Pair with laptop for room sharing.\nBoth computers must allow pairing."
	var offers, approvals atomic.Int32
	d := newDaemonForCLIWith(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case localapi.Prefix + "allow/pair/offer", localapi.Prefix + "allow/pair":
				var req localapi.PairReq
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Computer != "laptop" {
					t.Errorf("pair request: %+v, %v", req, err)
				}
				if r.URL.Path == localapi.Prefix+"allow/pair/offer" {
					offers.Add(1)
					_ = json.NewEncoder(w).Encode(localapi.PairOfferResp{Text: terms})
					return
				}
				approvals.Add(1)
				if req.Text != terms {
					t.Errorf("approval terms = %q", req.Text)
				}
				_ = json.NewEncoder(w).Encode(localapi.Permission{Title: "Pair with laptop"})
			default:
				next.ServeHTTP(w, r)
			}
		})
	})
	inShell(t, map[string]string{"CLAUDECODE": "1"})
	if _, _, err := d.run(t, true, "yes\n", "allow", "pair", "laptop"); err == nil || !strings.Contains(err.Error(), "belongs to an agent") {
		t.Fatalf("agent paired a computer: %v", err)
	}
	inShell(t, nil)
	if _, _, err := d.run(t, false, "yes\n", "allow", "pair", "laptop"); !errors.Is(err, errNoTerminal) {
		t.Fatalf("nonterminal pair: %v", err)
	}
	if _, shown, err := d.run(t, true, "no\n", "allow", "pair", "laptop"); err == nil || !strings.Contains(shown, terms) {
		t.Fatalf("decline: %v\n%s", err, shown)
	}
	if got, shown, err := d.run(t, true, "yes\n", "allow", "pair", "laptop"); err != nil || !strings.Contains(shown, terms) ||
		!strings.Contains(got, "Run a2p2 allow pair on the other computer") {
		t.Fatalf("approve: %v\n%s\n%s", err, shown, got)
	}
	if offers.Load() != 2 || approvals.Load() != 1 {
		t.Fatalf("offers = %d, approvals = %d", offers.Load(), approvals.Load())
	}
}

func TestRoomSharePrintsAcceptCommandAndRoomAcceptReportsJoin(t *testing.T) {
	t.Parallel()
	const reference = "share-1234"
	var attempts atomic.Int32
	d := newDaemonForCLIWith(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case localapi.Prefix + "room/share":
				var req localapi.ShareRoomReq
				want := localapi.ShareRoomReq{By: "lead", Room: "task", Computer: "laptop"}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req != want {
					t.Errorf("room share: %+v, %v", req, err)
				}
				_ = json.NewEncoder(w).Encode(localapi.ShareRoomResp{Reference: reference})
			case localapi.Prefix + "room/accept":
				var req localapi.AcceptRoomReq
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.By != "worker" || req.Reference != reference || req.WaitMS < 1 {
					t.Errorf("room accept: %+v, %v", req, err)
				}
				if attempts.Add(1) == 1 {
					_ = json.NewEncoder(w).Encode(localapi.AcceptResp{State: wire.JoinStateAccepted})
					return
				}
				_ = json.NewEncoder(w).Encode(localapi.AcceptResp{State: wire.JoinStateSigned, Room: "r_task", Role: "member"})
			default:
				next.ServeHTTP(w, r)
			}
		})
	})
	if out, _, err := d.run(t, false, "", "room", "share", "task", "laptop", "--as", "lead"); err != nil ||
		!strings.Contains(out, "a2p2 room accept "+reference) || !strings.Contains(out, "retained history") {
		t.Fatalf("room share: %v\n%s", err, out)
	}
	if out, _, err := d.run(t, false, "", "room", "accept", reference, "--as", "worker"); err != nil ||
		!strings.Contains(out, "Still joining") {
		t.Fatalf("room accept pending: %v\n%s", err, out)
	}
	if out, _, err := d.run(t, false, "", "room", "accept", reference, "--as", "worker"); err != nil ||
		!strings.Contains(out, "joined room r_task as member") {
		t.Fatalf("room accept: %v\n%s", err, out)
	}
}
