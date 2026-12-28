package handlers

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Channels drive all ordering. The timeout only guards against deadlocks.
func awaitSessionSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for session queue")
	}
}

func assertSessionQueueDrained(t *testing.T, q *sessionQueue) {
	t.Helper()
	drained := make(chan struct{})
	go func() {
		q.wg.Wait()
		close(drained)
	}()
	awaitSessionSignal(t, drained)
	if len(q.chats) != 0 || len(q.pending) != 0 || len(q.active) != 0 {
		t.Fatalf("resources left behind: chats=%d pending=%d active=%d", len(q.chats), len(q.pending), len(q.active))
	}
}

func TestSessionQueueFIFOAndIndependentChats(t *testing.T) {
	q := newSessionQueue(2, 8)
	started, gate := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	order := make(chan int, 4)
	q.submit(1, false, func(context.Context) {
		close(started)
		<-gate
		order <- 1
	})
	awaitSessionSignal(t, started)
	for i := 2; i <= 4; i++ {
		q.submit(1, false, func(context.Context) { order <- i })
	}
	// The waiting jobs for chat 1 must not take the remaining worker.
	other := q.submit(2, false, func(context.Context) {})
	awaitSessionSignal(t, other)
	if len(order) != 0 {
		t.Fatal("a later message overtook the blocked first message")
	}
	release()
	assertSessionQueueDrained(t, q)
	close(order)
	for want := 1; want <= 4; want++ {
		if got := <-order; got != want {
			t.Fatalf("chat 1 completed message %d, want %d", got, want)
		}
	}
}

func TestSessionQueueGlobalConcurrencyLimit(t *testing.T) {
	const limit, jobs = 2, 12
	q := newSessionQueue(limit, jobs)
	started, gate := make(chan struct{}, jobs), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	var active atomic.Int32
	for i := 0; i < jobs; i++ {
		q.submit(int64(i), false, func(context.Context) {
			if n := active.Add(1); n > limit {
				t.Errorf("%d simultaneous handlers, limit %d", n, limit)
			}
			defer active.Add(-1)
			started <- struct{}{}
			<-gate
		})
	}
	for i := 0; i < limit; i++ {
		awaitSessionSignal(t, started)
	}
	release()
	assertSessionQueueDrained(t, q)
	if len(started) != jobs-limit {
		t.Fatal("not all pending jobs ran after slots were released")
	}
}

func TestSessionQueueRecoversPanicAndCleansUp(t *testing.T) {
	q := newSessionQueue(1, 2)
	gate := make(chan struct{})
	first := q.submit(1, false, func(context.Context) {
		<-gate
		panic("simulated handler failure")
	})
	var last context.Context
	second := q.submit(1, false, func(ctx context.Context) {
		last = ctx
		if ctx.Err() != nil {
			t.Error("previous failure canceled the next message")
		}
	})
	close(gate)
	awaitSessionSignal(t, first)
	awaitSessionSignal(t, second)
	assertSessionQueueDrained(t, q)
	if last == nil || last.Err() != context.Canceled {
		t.Fatal("last handler did not run or idle session was not canceled")
	}
}
