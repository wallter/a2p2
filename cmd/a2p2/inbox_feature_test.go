package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// fakeInbox is a daemon that answers status with features and inbox with
// the next step; it counts inbox calls.
type fakeInbox struct {
	features [][]string // one per status call
	inboxErr []error    // one per inbox call; then an empty answer
	statuses int
	brief    int
	inboxes  int
}

func (f *fakeInbox) CallRaw(_ context.Context, name string, req any, resp any) ([]byte, error) {
	switch name {
	case "status":
		fs := f.features[min(f.statuses, len(f.features)-1)]
		f.statuses++
		if q, ok := req.(localapi.StatusReq); ok && q.Brief {
			f.brief++
		}
		b, _ := json.Marshal(localapi.Status{Features: fs})
		return b, json.Unmarshal(b, resp)
	case "inbox", "inbox_wait":
		i := f.inboxes
		f.inboxes++
		if i < len(f.inboxErr) && f.inboxErr[i] != nil {
			return nil, f.inboxErr[i]
		}
		b := []byte(`{"entries":[],"waiting":[]}`)
		return b, json.Unmarshal(b, resp)
	}
	panic(name)
}

func TestFilteredInboxIsRefusedByADaemonWithoutTheFeatureAndSendsNothing(t *testing.T) {
	for _, q := range []localapi.InboxReq{{After: "x"}, {From: []string{"a"}}, {First: []string{"DONE"}}, {Thread: "t"}} {
		f := &fakeInbox{features: [][]string{{localapi.FeatureAgentStatus}}}
		for _, wait := range []int64{0, 1} {
			_, _, err := readInbox(context.Background(), f, q, 0+timeSeconds(wait))
			if err == nil || !strings.Contains(err.Error(), "restart it") || f.inboxes != 0 {
				t.Fatalf("%+v wait %d: %v, inbox calls %d", q, wait, err, f.inboxes)
			}
		}
	}
}

func TestFeatureIsCheckedAgainAfterAnOutage(t *testing.T) {
	shortTurns(t, 50*time.Millisecond, time.Millisecond, 5*time.Second)
	f := &fakeInbox{
		features: [][]string{{localapi.FeatureInboxFilters}, {localapi.FeatureAgentStatus}},
		inboxErr: []error{&localapi.Error{Msg: "gone", Code: node.ErrorUnavailable, Retryable: true}},
	}
	_, _, err := readInbox(context.Background(), f, localapi.InboxReq{First: []string{"DONE"}}, timeSeconds(3600))
	if f.statuses != 2 || f.brief != 2 {
		t.Fatalf("expected two brief checks across the outage, got %d brief of %d", f.brief, f.statuses)
	}
	if err == nil || !strings.Contains(err.Error(), "restart it") || f.inboxes != 1 {
		t.Fatalf("%v, inbox calls %d", err, f.inboxes)
	}
}

func TestAnUnfilteredInboxNeedsNoFeature(t *testing.T) {
	f := &fakeInbox{features: [][]string{nil}}
	if _, _, err := readInbox(context.Background(), f, localapi.InboxReq{}, 0); err != nil || f.statuses != 0 {
		t.Fatalf("%v %d", err, f.statuses)
	}
}

func timeSeconds(n int64) time.Duration { return time.Duration(n) * time.Second }

// A daemon that predates the options has no inbox_wait route: a filtered
// call that meets its 404 is refused, never retried unfiltered.
type oldDaemon struct{ routes []string }

func (f *oldDaemon) CallRaw(_ context.Context, name string, _ any, resp any) ([]byte, error) {
	f.routes = append(f.routes, name)
	if name == "status" {
		b, _ := json.Marshal(localapi.Status{Features: []string{localapi.FeatureInboxFilters}})
		return b, json.Unmarshal(b, resp)
	}
	return nil, &localapi.Error{Msg: "no such call", Unknown: true}
}

func TestAFilteredReadGoesToInboxWaitAndAnOlderDaemonsRefusalIsNotRetried(t *testing.T) {
	f := &oldDaemon{}
	_, _, err := readInbox(context.Background(), f, localapi.InboxReq{First: []string{"DONE"}}, 0)
	if err == nil || !strings.Contains(err.Error(), "restart it") || f.routes[len(f.routes)-1] != "inbox_wait" {
		t.Fatalf("%v %v", err, f.routes)
	}
	f = &oldDaemon{}
	readInbox(context.Background(), f, localapi.InboxReq{}, 0)
	if f.routes[len(f.routes)-1] != "inbox" {
		t.Fatalf("a plain read keeps its route: %v", f.routes)
	}
}
