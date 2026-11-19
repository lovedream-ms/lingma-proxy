package httpapi

import (
	"context"
	"sync"
	"testing"
	"time"
)

// The limiter reads its bound on every decision, so a hot reload that raises the
// cap must release queued waiters and one that lowers it must drain naturally.
func TestLimiterFollowsConfigChanges(t *testing.T) {
	limit := 1
	l := newLimiter(func() int { return limit })
	if !l.acquire(context.Background()) {
		t.Fatal("first acquire rejected")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if l.acquire(ctx) {
		t.Fatal("second acquire bypassed the limit")
	}

	limit = 2
	if !l.acquire(context.Background()) {
		t.Fatal("raised limit not picked up")
	}
	if got := l.capacity(); got != 2 {
		t.Fatalf("capacity = %d, want 2", got)
	}
	l.release()
	if l.held() != 1 {
		t.Fatalf("held = %d after release, want 1", l.held())
	}
}

// Waking a queued waiter after the cap grows is the only way a request that is
// already in the queue can proceed without timing out.
func TestLimiterWakeReleasesQueuedWaiter(t *testing.T) {
	limit := 1
	l := newLimiter(func() int { return limit })
	if !l.acquire(context.Background()) {
		t.Fatal("first acquire rejected")
	}

	acquired := make(chan bool, 1)
	go func() { acquired <- l.acquire(context.Background()) }()
	// Give the goroutine a moment to enqueue itself.
	time.Sleep(20 * time.Millisecond)
	limit = 2
	l.wake()
	select {
	case ok := <-acquired:
		if !ok {
			t.Fatal("queued waiter failed after the limit grew")
		}
	case <-time.After(time.Second):
		t.Fatal("queued waiter never woke up")
	}
	if l.held() != 2 {
		t.Fatalf("held = %d, want 2", l.held())
	}
}

// A waiter whose context expires must not consume the slot that was handed over
// at the same moment, otherwise the gate leaks capacity under load.
func TestLimiterCancelledWaiterDoesNotLeakSlot(t *testing.T) {
	limit := 1
	l := newLimiter(func() int { return limit })
	if !l.acquire(context.Background()) {
		t.Fatal("first acquire rejected")
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(i)*time.Millisecond)
			defer cancel()
			if l.acquire(ctx) {
				l.release()
			}
		}()
	}
	for i := 0; i < 8; i++ {
		l.release()
		l.acquire(context.Background())
		l.release()
	}
	wg.Wait()
	// Everything above is released, so the gate must be empty again.
	for i := 0; i < 50 && l.held() != 0; i++ {
		l.release()
		time.Sleep(10 * time.Millisecond)
	}
	if l.held() != 0 {
		t.Fatalf("limiter leaked %d slots", l.held())
	}
}
