package quickwheel

import (
	"sync"
	"sync/atomic"
)

type replayEvent struct {
	msg   uintptr
	point triggerPoint
	data  uint32
}

// Low-level hooks must return before SendInput can traverse the hook chain.
// One worker preserves down/up order without waiting in a hook callback.
type replayQueue struct {
	mu      sync.Mutex
	pending []replayEvent
	head    int
	closing bool
	wake    chan struct{}
	done    chan struct{}
	count   atomic.Int64
}

func newReplayQueue(send func(replayEvent)) *replayQueue {
	q := &replayQueue{wake: make(chan struct{}, 1), done: make(chan struct{})}
	go func() {
		defer close(q.done)
		for range q.wake {
			for {
				q.mu.Lock()
				if q.head == len(q.pending) {
					closing := q.closing
					q.mu.Unlock()
					if closing {
						return
					}
					break
				}
				e := q.pending[q.head]
				q.head++
				if q.head == len(q.pending) {
					q.pending = q.pending[:0]
					q.head = 0
				}
				q.mu.Unlock()
				send(e)
				q.count.Add(-1)
			}
		}
	}()
	return q
}

func (q *replayQueue) enqueue(e replayEvent) {
	q.count.Add(1)
	q.mu.Lock()
	q.pending = append(q.pending, e)
	q.mu.Unlock()
	q.signal()
}

func (q *replayQueue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// Called after UnhookWindowsHookEx, so a worker's own replay never waits for
// a callback on the stopped hook thread. No producer remains at this point.
func (q *replayQueue) close() {
	q.mu.Lock()
	q.closing = true
	q.mu.Unlock()
	q.signal()
	<-q.done
}
