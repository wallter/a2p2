package main

import (
	"cmp"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

const (
	inboxTurn    = node.MaxWait
	waitRetry    = 2 * time.Second
	registerTry  = 5 * time.Second
	waitRetryFor = 2 * time.Minute
	waitRetryCap = 30 * time.Second
)

// waitPace is how long one call of a waiting command lasts and how it retries.
// The zero value is the pace the program runs at; a test sets on its own
// command only what it has to shorten.
type waitPace struct {
	turn, retry, retryFor, retryCap, registration time.Duration
}

func (p waitPace) filled() waitPace {
	p.turn = cmp.Or(p.turn, inboxTurn)
	p.retry = cmp.Or(p.retry, waitRetry)
	p.retryFor = cmp.Or(p.retryFor, waitRetryFor)
	p.retryCap = cmp.Or(p.retryCap, waitRetryCap)
	p.registration = cmp.Or(p.registration, registerTry)
	return p
}
