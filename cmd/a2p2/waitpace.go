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
	waitGone     = 10 * time.Second // more than a restart or an upgrade takes, a service's RestartSec=3 included
	waitRetryCap = 30 * time.Second
)

// waitPace is how long one call of a waiting command lasts and how it retries.
// gone is how long the daemon may be away before
// the wait ends. The zero value is the pace the program runs at; a test sets on its own
// command only what it has to shorten.
type waitPace struct {
	turn, retry, gone, retryCap, registration time.Duration
}

func (p waitPace) filled() waitPace {
	p.turn = cmp.Or(p.turn, inboxTurn)
	p.retry = cmp.Or(p.retry, waitRetry)
	p.gone = cmp.Or(p.gone, waitGone)
	p.retryCap = cmp.Or(p.retryCap, waitRetryCap)
	p.registration = cmp.Or(p.registration, registerTry)
	return p
}
