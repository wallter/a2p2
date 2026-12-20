package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
)

type routeRecorder struct{ routes []string }

func (f *routeRecorder) CallRaw(_ context.Context, name string, _ any, resp any) ([]byte, error) {
	f.routes = append(f.routes, name)
	b := []byte(`{"entries":[],"waiting":[]}`)
	return b, json.Unmarshal(b, resp)
}

func TestAQueryNeedingAFeatureTheDaemonLacksIsRefusedOnceAndReadsNothing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		q        localapi.InboxReq
		features []string
	}{
		{localapi.InboxReq{After: "x"}, nil},
		{localapi.InboxReq{From: []string{"a"}}, []string{localapi.FeatureSendClientRef}},
		{localapi.InboxReq{First: []string{"DONE"}}, nil},
		{localapi.InboxReq{Thread: "t"}, nil},
		{localapi.InboxReq{NotFirst: []string{"x"}}, []string{localapi.FeatureInboxFilters}},
		{localapi.InboxReq{WaitMark: true}, []string{localapi.FeatureInboxFilters}},
		{localapi.InboxReq{Snapshot: true}, []string{localapi.FeatureInboxFilters, localapi.FeatureWaitMark}},
	} {
		for _, wait := range []time.Duration{0, time.Second} {
			f := &routeRecorder{}
			_, _, err := readInboxRide(t.Context(), f, tc.q, wait, waitRide{Features: tc.features})
			if !localapi.IsVersion(err) || !strings.Contains(err.Error(), "a2p2 stop") || len(f.routes) != 0 {
				t.Fatalf("%+v wait %s: %v, calls %v", tc.q, wait, err, f.routes)
			}
		}
	}
}

func TestAnUnfilteredInboxNeedsNoFeature(t *testing.T) {
	t.Parallel()
	f := &routeRecorder{}
	if _, _, err := readInboxRide(t.Context(), f, localapi.InboxReq{}, 0, waitRide{}); err != nil || len(f.routes) != 1 {
		t.Fatalf("%v %v", err, f.routes)
	}
}

func TestFilteredAndMarkedReadsKeepTheirOwnRoutes(t *testing.T) {
	t.Parallel()
	features := []string{localapi.FeatureInboxFilters, localapi.FeatureWaitMark, localapi.FeatureInboxSnapshot}
	for _, tc := range []struct {
		q     localapi.InboxReq
		route string
	}{
		{localapi.InboxReq{}, "inbox"},
		{localapi.InboxReq{First: []string{"DONE"}}, "inbox_wait"},
		{localapi.InboxReq{WaitMark: true}, "inbox_mark"},
	} {
		f := &routeRecorder{}
		readInboxRide(t.Context(), f, tc.q, 0, waitRide{Features: features})
		if len(f.routes) != 1 || f.routes[0] != tc.route {
			t.Fatalf("%+v went to %v, want %s", tc.q, f.routes, tc.route)
		}
	}
}
