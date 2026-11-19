package httpapi

import (
	"context"
	"sync"
)

// limiter is a resizable concurrency gate. A plain channel semaphore cannot
// shrink or grow after it is built, but max_concurrent_requests is hot-reloadable,
// so slots are tracked as a counter with an explicit waiter queue instead.
//
// A released slot is handed straight to the first waiter and stays counted, which
// keeps the invariant "inUse never exceeds the limit observed at any instant" while
// still letting a lowered limit take effect as holders drain.
type limiter struct {
	mu      sync.Mutex
	inUse   int
	waiters []chan struct{}
	// limit reports the current maximum; it is read on every decision so config
	// reloads apply without rebuilding the server.
	limit func() int
}

func newLimiter(limit func() int) *limiter {
	return &limiter{limit: limit}
}

func (l *limiter) currentLimit() int {
	if l.limit == nil {
		return 1
	}
	return max(1, l.limit())
}

// acquire takes a slot or blocks until ctx is done.
func (l *limiter) acquire(ctx context.Context) bool {
	if err := ctx.Err(); err != nil {
		return false
	}
	l.mu.Lock()
	if l.inUse < l.currentLimit() {
		l.inUse++
		l.mu.Unlock()
		return true
	}
	token := make(chan struct{}, 1)
	l.waiters = append(l.waiters, token)
	l.mu.Unlock()

	select {
	case <-token:
		// The slot was handed over and is already counted in inUse.
		return true
	case <-ctx.Done():
	}

	// Cancelled while queued. Either drop ourselves from the queue, or, if a slot
	// was handed over in the meantime, give it back so it is never leaked.
	l.mu.Lock()
	select {
	case <-token:
		l.mu.Unlock()
		l.release()
		return false
	default:
	}
	for index, waiter := range l.waiters {
		if waiter == token {
			l.waiters = append(l.waiters[:index], l.waiters[index+1:]...)
			break
		}
	}
	l.mu.Unlock()
	return false
}

// release frees one slot, preferring a queued waiter.
func (l *limiter) release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.waiters) > 0 {
		next := l.waiters[0]
		l.waiters = append([]chan struct{}{}, l.waiters[1:]...)
		// The token is buffered, so this send never blocks while the lock is held.
		next <- struct{}{}
		return
	}
	if l.inUse > 0 {
		l.inUse--
	}
}

// wake hands out slots that became available because the limit grew.
func (l *limiter) wake() {
	l.mu.Lock()
	defer l.mu.Unlock()
	limit := l.currentLimit()
	for l.inUse < limit && len(l.waiters) > 0 {
		next := l.waiters[0]
		l.waiters = append([]chan struct{}{}, l.waiters[1:]...)
		l.inUse++
		next <- struct{}{}
	}
}

// capacity reports the effective limit for /metrics.
func (l *limiter) capacity() int { return l.currentLimit() }

// inUse reports how many slots are currently held.
func (l *limiter) held() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.inUse
}
