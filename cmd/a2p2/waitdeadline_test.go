package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

type inboxCall func(context.Context, time.Duration) error

func (call inboxCall) CallRaw(ctx context.Context, _ string, req, resp any) ([]byte, error) {
	wait := time.Duration(req.(localapi.InboxReq).WaitMS) * time.Millisecond
	if err := call(ctx, wait); err != nil {
		return nil, err
	}
	resp.(*localapi.InboxResp).Earlier = 1
	return []byte(`{"entries":[],"waiting":[],"earlier":1}`), nil
}

func TestInboxWaitDeadline(t *testing.T) {
	t.Parallel()
	const wait = node.MaxWait + time.Second
	away := errors.New("disconnected")
	for _, scenario := range []string{"empty", "outage", "hung", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				ctx, cancel := context.WithTimeout(t.Context(), 2*wait)
				defer cancel()
				calls := 0
				call := inboxCall(func(ctx context.Context, turn time.Duration) error {
					calls++
					if calls > 8 || turn <= 0 {
						t.Fatalf("unexpected call %d with wait %s", calls, turn)
					}
					end, ok := ctx.Deadline()
					if !ok || end.After(start.Add(wait)) || time.Until(end) > turn+waitMargin {
						t.Errorf("call %d waits %s with deadline %s from start", calls, turn, end.Sub(start))
					}
					switch scenario {
					case "cancel":
						return away
					case "hung":
						<-ctx.Done()
						return ctx.Err()
					case "outage":
						if calls >= 2 {
							return away
						}
					}
					select {
					case <-time.After(turn):
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				})
				if scenario == "cancel" {
					go func() {
						synctest.Wait()
						cancel()
					}()
				}
				raw, res, err := readInboxRide(ctx, call, localapi.InboxReq{}, wait, waitRide{})
				elapsed := time.Since(start)
				switch scenario {
				case "empty":
					if err != nil || len(raw) == 0 || res.Earlier != 1 || calls != 2 || elapsed != wait {
						t.Fatalf("empty after %s, %d calls: %s %v", elapsed, calls, raw, err)
					}
				case "outage":
					if !errors.Is(err, away) || calls < 2 || calls > 8 || elapsed != wait {
						t.Fatalf("outage after %s, %d calls: %v", elapsed, calls, err)
					}
				case "hung":
					if !errors.Is(err, context.DeadlineExceeded) || elapsed != wait || calls != 1 {
						t.Fatalf("hung after %s, %d calls: %v", elapsed, calls, err)
					}
				case "cancel":
					if !errors.Is(err, context.Canceled) || elapsed != 0 || calls != 1 {
						t.Fatalf("cancelled after %s, %d calls: %v", elapsed, calls, err)
					}
				}
			})
		})
	}
}

func TestInboxHungCallHasItsOwnDeadline(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), inboxWaitMax)
		defer cancel()
		calls := 0
		call := inboxCall(func(ctx context.Context, turn time.Duration) error {
			calls++
			if calls == 1 {
				<-ctx.Done()
				return ctx.Err()
			}
			return &localapi.Error{Code: node.ErrorVersion}
		})
		_, _, err := readInboxRide(ctx, call, localapi.InboxReq{}, time.Hour, waitRide{})
		if elapsed := time.Since(start); !localapi.IsVersion(err) || calls != 2 || elapsed != inboxTurn+waitMargin+waitRetry {
			t.Fatalf("%d calls in %s, last error %v", calls, elapsed, err)
		}
	})
}

func idleUntilWindow(ctx context.Context, d *wakeDelivery) {
	select {
	case <-ctx.Done():
	case <-time.After(time.Until(d.idleStart())):
	}
}

func TestWatchMailRearmsAndBoundsRetries(t *testing.T) {
	t.Parallel()
	failed := errors.New("adapter failed")
	stop := &localapi.Error{Code: node.ErrorNotFound, Msg: "unconfirmed"}
	for _, tc := range []struct {
		name    string
		results []error
		seconds []int
		exit    int
	}{
		{"burst and timeout", []error{nil, errWaitRanOut, stop}, []int{0, 2, 2}, 2},
		{"failure limit", []error{failed, failed, failed, failed, failed}, []int{0, 5, 10, 15, 20}, 1},
		{"recovery", []error{failed, failed, failed, nil, failed, failed, errWaitRanOut, failed, failed, failed, stop}, []int{0, 5, 10, 15, 17, 22, 27, 27, 32, 37, 42}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start, calls := time.Now(), 0
				d := new(wakeDelivery)
				err := d.watchMail(t.Context(), func() error {
					idleUntilWindow(t.Context(), d)
					if calls >= len(tc.results) {
						t.Fatal("unexpected redelivery")
					}
					if elapsed := time.Since(start); elapsed != time.Duration(tc.seconds[calls])*time.Second {
						t.Fatalf("call %d at %s", calls, elapsed)
					}
					calls++
					return tc.results[calls-1]
				})
				if calls != len(tc.results) || exitCode(err) != tc.exit {
					t.Fatalf("calls %d, exit %d: %v", calls, exitCode(err), err)
				}
			})
		})
	}
}

func TestWatchMailCancellationInterruptsPauses(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		result    error
		wantCalls int
	}{{nil, 2}, {errors.New("adapter failed"), 1}} {
		result, wantCalls := tc.result, tc.wantCalls
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			start := time.Now()
			time.AfterFunc(time.Second, cancel)
			calls := 0
			d := new(wakeDelivery)
			err := d.watchMail(ctx, func() error { idleUntilWindow(ctx, d); calls++; return result })
			if err != nil || calls != wantCalls || time.Since(start) != time.Second {
				t.Fatalf("calls %d, elapsed %s: %v", calls, time.Since(start), err)
			}
		})
	}
}

type stalledMarkCommit struct {
	calls int
	first time.Duration
}

func (s *stalledMarkCommit) CallRaw(ctx context.Context, name string, req, _ any) ([]byte, error) {
	if name != "inbox_mark_commit" || req != (localapi.MarkCommitReq{Agent: "bob", Mark: "token"}) {
		return nil, &localapi.Error{Msg: "unexpected commit"}
	}
	s.calls++
	start := time.Now()
	<-ctx.Done()
	if s.calls == 1 {
		s.first = time.Since(start)
	}
	return nil, ctx.Err()
}

func TestMarkCommitAttemptsShareOneDeadline(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		client := new(stalledMarkCommit)
		err := commitMark(client, "bob", "token")
		if !errors.Is(err, context.DeadlineExceeded) || client.calls != 2 || client.first != time.Second || time.Since(start) != 2*time.Second {
			t.Fatalf("commit took %s across %d attempts (first %s): %v", time.Since(start), client.calls, client.first, err)
		}
	})
}

func TestWatchRearmsWithinGroupingWindow(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := wakeDelivery{}
		calls := 0
		stop := &localapi.Error{Code: node.ErrorNotFound, Msg: "stop"}
		err := d.watchMail(t.Context(), func() error {
			calls++
			switch calls {
			case 1:
				return nil
			case 2:
				if left := time.Until(d.groupUntil); left != 2*time.Second {
					t.Fatalf("initial window %s", left)
				}
				return nil
			case 3, 4:
				want := time.Duration(2*(calls-2)) * time.Second
				if left := time.Until(d.groupUntil); left != want || d.idleStart() != d.groupUntil {
					t.Fatalf("call %d window %s", calls, left)
				}
				time.Sleep(want)
				d.overlap = true
				return nil
			case 5:
				if left := time.Until(d.groupUntil); left != 8*time.Second {
					t.Fatalf("counted grouping time as idle: %s", left)
				}
				return nil
			case 6:
				if left := time.Until(d.groupUntil); left != 2*time.Second {
					t.Fatalf("caught-up reader kept a long window: %s", left)
				}
				time.Sleep(time.Until(d.groupUntil) + 8*time.Second)
				d.overlap = true
				return nil
			default:
				if left := time.Until(d.groupUntil); left != 2*time.Second {
					t.Fatalf("idle gap did not reset grouping: %s", left)
				}
				return stop
			}
		})
		if err != stop || calls != 7 {
			t.Fatalf("calls %d: %v", calls, err)
		}
	})
}

type groupProbe func(localapi.InboxReq)

func (p groupProbe) CallRaw(_ context.Context, _ string, req, resp any) ([]byte, error) {
	p(req.(localapi.InboxReq))
	return []byte("{}"), nil
}

func TestGroupWindowAcrossInboxTurns(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		ride := waitRide{Any: true, Forever: true, GroupUntil: start.Add(4 * time.Second), Features: []string{localapi.FeatureInboxFilters, localapi.FeatureWaitMark, localapi.FeatureGroupWake}}
		calls := 0
		probe := groupProbe(func(q localapi.InboxReq) {
			calls++
			left := max(int64(0), time.Until(ride.GroupUntil).Milliseconds())
			if q.GroupMS != left {
				t.Fatalf("group %d, remaining %d", q.GroupMS, left)
			}
			time.Sleep(time.Second)
		})
		_, _, err := readInboxRide(t.Context(), probe, localapi.InboxReq{WaitMark: true, SignalOnly: true}, 5*time.Second, ride)
		if err != nil || calls != 5 {
			t.Fatalf("%d calls: %v", calls, err)
		}
	})
}

func TestAGroupWindowNeedsTheGroupWakeFeatureAndSendsNothingWithout(t *testing.T) {
	t.Parallel()
	ride := waitRide{Any: true, Forever: true, GroupUntil: time.Now().Add(4 * time.Second), Features: []string{localapi.FeatureInboxFilters, localapi.FeatureWaitMark}}
	probe := groupProbe(func(localapi.InboxReq) { t.Error("read without group wake") })
	if _, _, err := readInboxRide(t.Context(), probe, localapi.InboxReq{WaitMark: true, SignalOnly: true}, 5*time.Second, ride); !localapi.IsVersion(err) {
		t.Fatal(err)
	}
}

func TestWatchGroupsPacedUnreadMail(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		short bool
		want  []int
	}{
		{true, []int{0, 5, 10, 18, 26, 34, 42, 50, 58, 66}},
		{false, []int{0, 5, 10, 18, 26, 34, 42, 50, 58, 66}},
	} {
		synctest.Test(t, func(t *testing.T) {
			d := wakeDelivery{}
			start := time.Now()
			stop := &localapi.Error{Code: node.ErrorNotFound, Msg: "stop"}
			var wakes []int
			next := 0
			err := d.watchMail(t.Context(), func() error {
				if next > 60 {
					return stop
				}
				arrival := start.Add(time.Duration(next) * time.Second)
				if tc.short {
					deadline := d.idleStart().Add(time.Second)
					if !arrival.Before(deadline) {
						time.Sleep(time.Until(deadline))
						return errWaitRanOut
					}
				}
				time.Sleep(time.Until(arrival))
				time.Sleep(time.Until(d.groupUntil))
				at := int(time.Since(start) / time.Second)
				wakes = append(wakes, at)
				d.overlap = next > 0

				next = (at/5 + 1) * 5
				return nil
			})
			if err != stop || !slices.Equal(wakes, tc.want) {
				t.Fatalf("short=%v wake times %v, want %v: %v", tc.short, wakes, tc.want, err)
			}
		})
	}
}

func TestWatchCountsIdleAcrossShortTimeouts(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := wakeDelivery{}
		start := time.Now()
		stop := &localapi.Error{Code: node.ErrorNotFound, Msg: "stop"}
		calls := 0
		err := d.watchMail(t.Context(), func() error {
			calls++
			switch {
			case calls == 1:
				return nil
			case calls == 2:
				time.Sleep(time.Until(d.groupUntil))
				d.overlap = true
				return nil
			case calls <= 10:
				time.Sleep(time.Until(d.idleStart().Add(time.Second)))
				return errWaitRanOut
			case calls == 11:
				if elapsed := time.Since(start); elapsed != 14*time.Second {
					t.Fatalf("idle after %s, want 14s", elapsed)
				}
				d.overlap = true
				return nil
			default:
				if left := time.Until(d.groupUntil); left != 2*time.Second {
					t.Fatalf("after eight idle seconds got %s", left)
				}
				return stop
			}
		})
		if err != stop || calls != 12 {
			t.Fatalf("calls %d: %v", calls, err)
		}
	})
}

type inboxDeadlineCall func(context.Context, localapi.InboxReq, *localapi.InboxResp) ([]byte, error)

func (f inboxDeadlineCall) CallRaw(ctx context.Context, _ string, req, resp any) ([]byte, error) {
	return f(ctx, req.(localapi.InboxReq), resp.(*localapi.InboxResp))
}

func TestLevelChangeSurvivesAStalledFinalPoll(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const levels = `[{"level":"addressed","future":1}]`
		calls := 0
		call := inboxDeadlineCall(func(ctx context.Context, q localapi.InboxReq, page *localapi.InboxResp) ([]byte, error) {
			calls++
			var raw []byte
			switch calls {
			case 1:
				raw = []byte(`{"entries":[],"levels":` + levels + `,"poll":1}`)
			case 2:
				raw = []byte(`{"entries":[],"poll":2}`)
			default:
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return raw, json.Unmarshal(raw, page)
		})
		q := localapi.InboxReq{Level: "addressed"}
		raw, page, err := readInboxRide(t.Context(), call, q, time.Second, waitRide{Any: true})
		var got map[string]json.RawMessage
		if decode := json.Unmarshal(raw, &got); err != nil || decode != nil || calls != 3 ||
			len(page.Levels) != 1 || page.Levels[0].Level != q.Level ||
			string(got["levels"]) != levels || string(got["poll"]) != "2" {
			t.Fatalf("%d calls, page %q, err=%v decode=%v", calls, raw, err, decode)
		}
	})
}

func TestThreadWaitKeepsBaselineAtDeadline(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"slow baseline", "stalled follow-up", "idle", "outage"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const wait = time.Second
				start := time.Now()
				calls := 0
				away := errors.New("disconnected")
				call := inboxDeadlineCall(func(ctx context.Context, q localapi.InboxReq, page *localapi.InboxResp) ([]byte, error) {
					calls++
					if calls == 1 {
						if q.WaitMS != 0 {
							t.Fatal("expected immediate baseline")
						}
						if scenario == "slow baseline" {
							time.Sleep(wait)
						}
					} else {
						if q.ThreadAfter != "root" || q.OtherAfter != "mail" {
							t.Fatalf("lost baseline: %+v", q)
						}
						if scenario == "outage" {
							time.Sleep(wait)
							return nil, away
						}
						if scenario == "stalled follow-up" {
							<-ctx.Done()
							return nil, ctx.Err()
						}
						time.Sleep(time.Duration(q.WaitMS) * time.Millisecond)
					}
					page.ThreadHead, page.OtherHead = "root", "mail"
					page.ThreadEntries = []localapi.Entry{{ID: "root"}}
					page.More = calls
					return []byte("snapshot"), nil
				})
				q := localapi.InboxReq{Thread: "root"}
				ride := waitRide{Any: true, Features: []string{localapi.FeatureInboxFilters}}
				raw, page, err := readInboxRide(t.Context(), call, q, wait, ride)
				wantCalls, wantMore := 2, 1
				switch scenario {
				case "slow baseline":
					wantCalls = 1
				case "idle":
					wantCalls, wantMore = 3, 3
				case "outage":
					if !errors.Is(err, away) || calls != 2 {
						t.Fatalf("outage after baseline: calls=%d err=%v", calls, err)
					}
					return
				}
				if err != nil || string(raw) != "snapshot" || len(page.ThreadEntries) != 1 || page.ThreadEntries[0].ID != "root" ||
					page.More != wantMore || calls != wantCalls || time.Since(start) != wait {
					t.Fatalf("calls=%d elapsed=%s raw=%q thread=%v more=%d err=%v", calls, time.Since(start), raw, page.ThreadEntries, page.More, err)
				}
			})
		})
	}
}
