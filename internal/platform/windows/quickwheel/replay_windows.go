package quickwheel

import (
	"sync"
	"sync/atomic"
	"time"
)

type replayEvent struct {
	msg   uintptr
	point triggerPoint
	data  uint32
}

const (
	replayCapacity = 64                     // button edges, after MOVE coalescing
	replayMaxAge   = 200 * time.Millisecond // how long one injection may lag
	replayStopWait = 500 * time.Millisecond // bounded join at shutdown
)

const (
	replayFull int32 = iota + 1
	replayExpired
	replayStopTimeout
	replayRejected
)

type replayEntry struct {
	event replayEvent
	at    time.Time
}

// One worker owns injection. The hook never waits for SendInput, and a stuck
// worker can neither grow the queue nor keep taking over physical input: the
// backlog is bounded, a stale batch fails open, and the wheel re-arms once the
// stuck call finally lands.
type replayQueue struct {
	mu         sync.Mutex
	pending    [replayCapacity]replayEntry
	head, size int
	inFlight   time.Time
	closing    bool
	stopBy     time.Time
	wake       chan struct{}
	done       chan struct{}
	count      atomic.Int64
	failure    atomic.Int32
	buttons    atomic.Uint32
}

func newReplayQueue(send func(replayEvent) bool) *replayQueue {
	q := &replayQueue{wake: make(chan struct{}, 1), done: make(chan struct{})}
	go func() {
		defer close(q.done)
		for range q.wake {
			for {
				q.mu.Lock()
				if q.size == 0 {
					failed, closing := q.failure.Load() != 0, q.closing
					q.mu.Unlock()
					if failed {
						// Balance buttons an in-flight injection may have landed
						// after the batch was abandoned, then re-arm the wheel: a
						// transient block must not disable it until restart.
						q.releaseButtons(send)
						q.heal()
					}
					if closing {
						return
					}
					break
				}
				entry := q.pending[q.head]
				q.head = (q.head + 1) % replayCapacity
				q.size--
				q.inFlight = entry.at
				q.mu.Unlock()
				ok := send(entry.event)
				if ok {
					q.noteInput(entry.event)
				}
				q.mu.Lock()
				q.inFlight = time.Time{}
				q.count.Add(-1)
				if !ok {
					q.failLocked(replayRejected)
				}
				q.mu.Unlock()
			}
		}
	}()
	return q
}

func (q *replayQueue) failLocked(reason int32) {
	if q.failure.Load() == 0 {
		q.failure.Store(reason)
		diagReplayFailure.Store(reason)
	}
	diagReplayDropped.Add(int64(q.size))
	q.count.Add(-int64(q.size))
	q.head, q.size = 0, 0
}

func (q *replayQueue) heal() {
	q.mu.Lock()
	// A shutdown that timed out stays failed: its native call may still land,
	// and a second worker would race it.
	if q.failure.Load() != replayStopTimeout && !q.closing {
		q.failure.Store(0)
		diagReplayFailure.Store(0)
	}
	q.mu.Unlock()
}

// checkAgeLocked fails the batch once its oldest event has lagged past the
// budget. Coalescing a MOVE must not refresh that age, or a steady stream of
// movement would postpone the verdict forever.
func (q *replayQueue) checkAgeLocked(now time.Time) {
	oldest := q.inFlight
	if oldest.IsZero() && q.size != 0 {
		oldest = q.pending[q.head].at
	}
	if !oldest.IsZero() && now.Sub(oldest) >= replayMaxAge {
		q.failLocked(replayExpired)
	}
}

// healthy reports whether the hook may keep taking gestures over. It never
// injects: the worker alone balances and re-arms, so the hook callback stays
// free of SendInput.
func (q *replayQueue) healthy(now time.Time) bool {
	if q.failure.Load() != 0 {
		return false
	}
	if q.count.Load() == 0 {
		return true
	}
	q.mu.Lock()
	q.checkAgeLocked(now)
	ok := q.failure.Load() == 0
	q.mu.Unlock()
	return ok
}

func (q *replayQueue) enqueue(e replayEvent) {
	q.mu.Lock()
	q.checkAgeLocked(time.Now())
	if q.closing || q.failure.Load() != 0 {
		q.mu.Unlock()
		return
	}
	// Replace only the last consecutive MOVE; never cross a button/wheel edge.
	if e.msg == triggerMove && q.size != 0 {
		last := (q.head + q.size - 1) % replayCapacity
		if q.pending[last].event.msg == triggerMove {
			q.pending[last].event = e
			q.mu.Unlock()
			return
		}
	}
	if q.count.Load() >= replayCapacity {
		q.failLocked(replayFull)
		q.mu.Unlock()
		q.signal()
		return
	}
	q.pending[(q.head+q.size)%replayCapacity] = replayEntry{e, time.Now()}
	q.size++
	q.count.Add(1)
	q.mu.Unlock()
	q.signal()
}

func replayButton(e replayEvent) (mask uint32, down bool) {
	switch e.msg {
	case 0x0201, 0x0202:
		return 1, e.msg == 0x0201
	case triggerDown, triggerUp:
		return 2, e.msg == triggerDown
	case 0x0207, 0x0208:
		return 4, e.msg == 0x0207
	case 0x020b, 0x020c:
		return uint32(4) << (e.data >> 16), e.msg == 0x020b
	}
	return 0, false
}

func (q *replayQueue) noteInput(e replayEvent) {
	mask, down := replayButton(e)
	if mask == 0 {
		return
	}
	for {
		old := q.buttons.Load()
		next := old &^ mask
		if down {
			next = old | mask
		}
		if q.buttons.CompareAndSwap(old, next) {
			return
		}
	}
}

// notePassedRelease records a release that reached the host directly, so a
// queued or late-landing press for the same button is not balanced twice.
func (q *replayQueue) notePassedRelease(e replayEvent) {
	if mask, down := replayButton(e); mask != 0 && !down {
		q.noteInput(e)
	}
}

// An in-flight syscall cannot be cancelled. If it lands after we gave up on the
// batch, balance only the buttons we actually injected.
func (q *replayQueue) releaseButtons(send func(replayEvent) bool) {
	for i, e := range [...]replayEvent{
		{msg: 0x0202}, {msg: triggerUp}, {msg: 0x0208},
		{msg: 0x020c, data: 1 << 16}, {msg: 0x020c, data: 2 << 16},
	} {
		if q.buttons.Load()&(1<<i) != 0 && send(e) {
			q.noteInput(e)
		}
	}
}

func (q *replayQueue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// Unhook before joining. A timeout is reported as failure, never as evidence
// that a native syscall has stopped; callers must not start another worker.
func (q *replayQueue) close() bool {
	q.mu.Lock()
	q.closing = true
	deadline := q.stopBy
	if deadline.IsZero() {
		deadline = time.Now().Add(replayStopWait)
	}
	q.mu.Unlock()
	q.signal()
	timer := time.NewTimer(max(0, time.Until(deadline)))
	defer timer.Stop()
	select {
	case <-q.done:
		return true
	case <-timer.C:
		q.mu.Lock()
		q.failLocked(replayStopTimeout)
		q.mu.Unlock()
		q.signal()
		return false
	}
}
