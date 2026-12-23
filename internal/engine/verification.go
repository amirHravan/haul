package engine

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"haul/internal/core"
)

// Budget paces the combined body reads of all range verifiers. The daemon
// reserves this portion of the global limit from aria2 while checks run.
type Budget struct {
	Rate    int64
	mu      sync.Mutex
	next    time.Time
	changed chan struct{}
}

func (b *Budget) Set(rate int64) {
	b.mu.Lock()
	if b.Rate != rate {
		if b.changed != nil {
			close(b.changed)
			b.changed = nil
		}
		b.Rate, b.next = rate, time.Time{}
	}
	b.mu.Unlock()
}
func (b *Budget) rate() int64 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Rate
}

func (b *Budget) wait(ctx context.Context, n int64) error {
	if b == nil {
		return ctx.Err()
	}
	for {
		b.mu.Lock()
		if b.Rate == 0 {
			b.mu.Unlock()
			return ctx.Err()
		}
		if b.changed == nil {
			b.changed = make(chan struct{})
		}
		changed := b.changed
		now := time.Now()
		if b.next.Before(now) {
			b.next = now
		}
		b.next = b.next.Add(time.Duration(float64(n) * float64(time.Second) / float64(b.Rate)))
		delay := time.Until(b.next)
		b.mu.Unlock()
		timer := time.NewTimer(delay)
		select {
		case <-changed:
			timer.Stop()
			continue
		case <-timer.C:
			return nil
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
}

type Check struct {
	Network            core.Network
	client             *http.Client
	Budget             *Budget
	JobBudget          *Budget
	Start              time.Time
	Received, Verified atomic.Int64
}
