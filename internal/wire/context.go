package wire

import "context"

// What a listener puts on the context of a request it hands on, and what a transport asks of the context of a request it
// sends.

type sourceKey struct{}

func WithSource(ctx context.Context, remoteAddr string) context.Context {
	return context.WithValue(ctx, sourceKey{}, remoteAddr)
}

// Source is the remote address WithSource put on the context, or "".
func Source(ctx context.Context) string {
	s, _ := ctx.Value(sourceKey{}).(string)
	return s
}

type holdNoticeKey struct{}

func WithHoldNotice(ctx context.Context, f func()) context.Context {
	return context.WithValue(ctx, holdNoticeKey{}, f)
}

// HoldNotice is the function WithHoldNotice put on the context, or nil.
func HoldNotice(ctx context.Context) func() {
	f, _ := ctx.Value(holdNoticeKey{}).(func())
	return f
}

type attemptKey struct{}

// Attempter is charged for each attempt a transport makes for one request.
type Attempter interface {
	Attempt(ctx context.Context) error
}

func WithAttempt(ctx context.Context, a Attempter) context.Context {
	return context.WithValue(ctx, attemptKey{}, a)
}

func PullAttempt(ctx context.Context) error {
	if t, ok := ctx.Value(attemptKey{}).(Attempter); ok {
		return t.Attempt(ctx)
	}
	return nil
}
