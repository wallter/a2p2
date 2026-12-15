package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// The fake clock runs the wait, the client's timeout and the retry timer.
type inboxCall func(context.Context, time.Duration) error

func (call inboxCall) CallRaw(ctx context.Context, _ string, req, resp any) ([]byte, error) {
	wait := time.Duration(req.(localapi.InboxReq).WaitMS) * time.Millisecond
	if err := call(ctx, wait); err != nil {
		return nil, err
	}
	resp.(*localapi.InboxResp).Earlier = 1
	return []byte(`{"entries":[],"waiting":[],"earlier":1}`), nil
}

// Requirements: A1
func TestInboxWaitDeadline(t *testing.T) {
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
						synctest.Wait() // the call failed and the retry timer is pending
						cancel()
					}()
				}
				raw, res, err := readInbox(ctx, call, localapi.InboxReq{}, wait)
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

// Requirements: A1
func TestInboxHungCallHasItsOwnDeadline(t *testing.T) {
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
		_, _, err := readInbox(ctx, call, localapi.InboxReq{}, time.Hour)
		if elapsed := time.Since(start); !localapi.IsVersion(err) || calls != 2 || elapsed != inboxTurn+waitMargin+waitRetry {
			t.Fatalf("%d calls in %s, last error %v", calls, elapsed, err)
		}
	})
}

func TestWatchMailRearmsAndBoundsRetries(t *testing.T) {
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
				err := watchMail(t.Context(), func() error {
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
	for _, result := range []error{nil, errors.New("adapter failed")} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			start := time.Now()
			time.AfterFunc(time.Second, cancel)
			calls := 0
			err := watchMail(ctx, func() error { calls++; return result })
			if err != nil || calls != 1 || time.Since(start) != time.Second {
				t.Fatalf("calls %d, elapsed %s: %v", calls, time.Since(start), err)
			}
		})
	}
}
