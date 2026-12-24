package node

import (
	"context"
	"sync"
	"time"
)

const (
	PullBudgetRate  = 15.0
	PullBudgetBurst = 30.0
	PullBudgetSlots = 3

	// A waiting pull has no answer that says when the peer holds it. Its slot is
	// free after twice the time in which the peer answered lately, within these.
	pullAdmitMin = 50 * time.Millisecond
	pullAdmitMax = time.Second

	pullBudgetKeys = 1024
)

const pullMaxRequests = 64

type pullBudget struct {
	mu          sync.Mutex
	rate, burst float64
	m           map[string]*budgetBucket
	overflow    *budgetBucket
}

type budgetBucket struct {
	slots  chan struct{}
	tokens float64
	last   time.Time
	users  int
	taken  int64
	answer time.Duration // how long the peer takes to answer; 0 if not known
}

func newPullBudget(rate, burst float64) *pullBudget {
	return &pullBudget{rate: rate, burst: burst, m: map[string]*budgetBucket{}}
}

func (b *pullBudget) fresh(now time.Time) *budgetBucket {
	return &budgetBucket{tokens: b.burst, last: now, slots: make(chan struct{}, PullBudgetSlots)}
}

func (b *pullBudget) use(peer string, now time.Time) *budgetBucket {
	k := b.m[peer]
	if k == nil {
		if len(b.m) >= pullBudgetKeys {
			for id, o := range b.m {
				if o.users == 0 && len(o.slots) == 0 && o.tokens+now.Sub(o.last).Seconds()*b.rate >= b.burst {
					delete(b.m, id)
					break
				}
			}
		}
		if len(b.m) >= pullBudgetKeys {
			if b.overflow == nil {
				b.overflow = b.fresh(now)
			}
			k = b.overflow
		} else {
			k = b.fresh(now)
			b.m[peer] = k
		}
	}
	k.users++
	return k
}

func (b *pullBudget) reserve(k *budgetBucket, now time.Time) time.Duration {
	k.tokens = min(b.burst, k.tokens+now.Sub(k.last).Seconds()*b.rate)
	k.last = now
	k.tokens--
	k.taken++
	if k.tokens >= 0 {
		return 0
	}
	return time.Duration(-k.tokens / b.rate * float64(time.Second))
}

func (b *pullBudget) refund(k *budgetBucket) {
	k.tokens = min(b.burst, k.tokens+1)
	k.taken--
}

func (b *pullBudget) pay(ctx context.Context, k *budgetBucket, d time.Duration, stop <-chan struct{}) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	var err error
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		err = ctx.Err()
	case <-stop:
		err = ErrWaitStopped
	}
	b.mu.Lock()
	b.refund(k)
	b.mu.Unlock()
	return err
}

func (b *pullBudget) takenBy(peer string) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if k := b.m[peer]; k != nil {
		return k.taken
	}
	return 0
}

func (x *Exchange) RequestsCharged(peer string) int64 { return x.budget.takenBy(peer) }

type pullTicket struct {
	b       *pullBudget
	k       *budgetBucket
	release sync.Once
	ended   sync.Once
}

func (b *pullBudget) admit(ctx context.Context, peer string, stop <-chan struct{}) (*pullTicket, error) {
	b.mu.Lock()
	k := b.use(peer, time.Now())
	b.mu.Unlock()
	t := &pullTicket{b: b, k: k}
	select {
	case k.slots <- struct{}{}:
	case <-ctx.Done():
		t.end()
		return nil, ctx.Err()
	case <-stop:
		t.end()
		return nil, ErrWaitStopped
	}
	b.mu.Lock()
	d := b.reserve(k, time.Now())
	b.mu.Unlock()
	if err := b.pay(ctx, k, d, stop); err != nil {
		t.admitted()
		t.end()
		return nil, err
	}
	return t, nil
}

func (t *pullTicket) admitted() { t.release.Do(func() { <-t.k.slots }) }

// waits is for a request that the peer will hold.
func (t *pullTicket) waits() {
	t.b.mu.Lock()
	d := pullAdmitMax
	if t.k.answer > 0 && t.k != t.b.overflow { // peers that share a bucket answer at different speeds
		d = min(max(2*t.k.answer, pullAdmitMin), pullAdmitMax)
	}
	t.b.mu.Unlock()
	time.AfterFunc(d, t.admitted)
}

// answeredIn notes how long a request that asked for no wait took. A slower
// answer counts at once, a faster one by half.
func (t *pullTicket) answeredIn(d time.Duration) {
	t.b.mu.Lock()
	defer t.b.mu.Unlock()
	t.k.answer = max(d, (t.k.answer+d)/2)
}

// refused notes that the peer had too much at once: it takes longer to hold a
// request than its answers say, so the slots are kept for the longest time
// until answers come fast again.
func (t *pullTicket) refused() {
	t.b.mu.Lock()
	defer t.b.mu.Unlock()
	t.k.answer = pullAdmitMax
}

func (t *pullTicket) cancel() {
	t.b.mu.Lock()
	t.b.refund(t.k)
	t.b.mu.Unlock()
	t.admitted()
	t.end()
}

func (t *pullTicket) done() {
	t.admitted()
	t.end()
}

func (t *pullTicket) end() {
	t.ended.Do(func() {
		t.b.mu.Lock()
		t.k.users--
		t.b.mu.Unlock()
	})
}

func (t *pullTicket) Attempt(ctx context.Context) error {
	t.b.mu.Lock()
	d := t.b.reserve(t.k, time.Now())
	t.b.mu.Unlock()
	return t.b.pay(ctx, t.k, d, nil)
}
