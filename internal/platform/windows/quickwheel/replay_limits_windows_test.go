package quickwheel

import (
	"sync"
	"testing"
	"time"
)

func blockedReplay(t *testing.T) (*replayQueue, func(), <-chan replayEvent) {
	t.Helper()
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	events := make(chan replayEvent, 128)
	first := true
	q := newReplayQueue(func(e replayEvent) bool {
		if first {
			first = false
			close(started)
			<-release
		}
		events <- e
		return true
	})
	t.Cleanup(func() {
		unblock()
		if !q.close() {
			t.Error("test replay did not finish")
		}
	})
	q.enqueue(replayEvent{msg: triggerDown, point: triggerPoint{10, 10}})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("test sink did not start")
	}
	return q, unblock, events
}

func TestReplayStaleInputFailsOpenAndCancelsLateClicks(t *testing.T) {
	q, unblock, events := blockedReplay(t)
	g := &triggerGesture{dx: 4, dy: 4, replay: q.enqueue, queue: q}
	now := time.Now().Add(replayMaxAge + time.Millisecond)
	for _, msg := range []uintptr{triggerMove, 0x0201, 0x0202, triggerDown, triggerUp} {
		if g.handle(replayEvent{msg: msg, point: triggerPoint{20, 20}}, now) {
			t.Fatal("stalled replay consumed physical input")
		}
	}
	if g.fire(now.Add(triggerHold)) || q.failure.Load() != replayExpired || q.count.Load() != 1 {
		t.Fatal("stalled replay armed a wheel or retained queued input")
	}
	unblock()
	if !q.close() {
		t.Fatal("recovered sink did not close")
	}
	// The already-entered DOWN cannot be cancelled. Balance it after return;
	// never play the discarded user clicks at their old positions.
	if len(events) != 2 || (<-events).msg != triggerDown || (<-events).msg != triggerUp {
		t.Fatal("stale clicks were replayed or in-flight DOWN was left held")
	}
}

func TestReplayCapacityFailsOpenOnCurrentEvent(t *testing.T) {
	q, _, _ := blockedReplay(t)
	g := &triggerGesture{replay: q.enqueue, queue: q}
	e := replayEvent{msg: 0x020a, data: 120 << 16}
	for range replayCapacity - 1 {
		if !g.handle(e, time.Now()) {
			t.Fatal("healthy ordered input bypassed replay")
		}
	}
	if g.handle(e, time.Now()) || q.failure.Load() != replayFull {
		t.Fatal("overflowing event was swallowed")
	}
	if q.count.Load() != 1 || g.handle(replayEvent{msg: 0x0201}, time.Now()) {
		t.Fatal("overflow retained backlog or continued taking over clicks")
	}
}

func TestReplayCoalescesOnlyAdjacentMoves(t *testing.T) {
	q, unblock, events := blockedReplay(t)
	for i := range 1000 {
		q.enqueue(replayEvent{msg: triggerMove, point: triggerPoint{int32(i), 20}})
	}
	q.enqueue(replayEvent{msg: 0x020a, data: 120 << 16})
	for i := range 1000 {
		q.enqueue(replayEvent{msg: triggerMove, point: triggerPoint{int32(i + 1000), 30}})
	}
	q.enqueue(replayEvent{msg: triggerUp})
	if q.count.Load() != 5 {
		t.Fatalf("movement grew replay backlog to %d", q.count.Load())
	}
	unblock()
	if !q.close() {
		t.Fatal("replay did not drain")
	}
	want := []replayEvent{
		{msg: triggerDown, point: triggerPoint{10, 10}},
		{msg: triggerMove, point: triggerPoint{999, 20}},
		{msg: 0x020a, data: 120 << 16},
		{msg: triggerMove, point: triggerPoint{1999, 30}},
		{msg: triggerUp},
	}
	if len(events) != len(want) {
		t.Fatalf("host got %d events, want %d", len(events), len(want))
	}
	for _, expected := range want {
		if got := <-events; got != expected {
			t.Fatalf("host got %+v, want %+v", got, expected)
		}
	}
}

func TestReplayRejectedInjectionDisablesTakeover(t *testing.T) {
	q := newReplayQueue(func(replayEvent) bool { return false })
	q.enqueue(replayEvent{msg: triggerDown})
	if !q.close() {
		t.Fatal("rejected input did not finish")
	}
	g := &triggerGesture{replay: q.enqueue, queue: q}
	if q.failure.Load() != replayRejected || g.handle(replayEvent{msg: triggerDown}, time.Now()) {
		t.Fatal("rejected injection continued consuming right presses")
	}
}

func TestTriggerNativeHoldAfterQueuedClick(t *testing.T) {
	f := newNativeFixture()
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	first := true
	opened := make(chan struct{}, 1)
	stop, err := startTrigger(func(int, int) { opened <- struct{}{} }, f.install, func(e replayEvent) bool {
		if first {
			first = false
			close(started)
			<-release
		}
		return f.inject(e)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	f.right(t, true)
	f.right(t, false)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("replay did not start")
	}
	f.right(t, true) // A fresh hold must arm even while the old click is queued.
	unblock()
	select {
	case <-opened:
	case <-time.After(triggerHold + time.Second):
		t.Fatal("queued click hid the next hold")
	}
	f.right(t, false)
}

func TestTriggerNativeStopKeepsPumpingUntilReplayDrains(t *testing.T) {
	f := newNativeFixture()
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	first := true
	stop, err := startTrigger(func(int, int) { t.Error("stopping listener opened a wheel") }, f.install, func(e replayEvent) bool {
		if first {
			first = false
			close(started)
			<-release
		}
		return f.inject(e)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	f.right(t, true)
	f.right(t, false)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("replay did not start")
	}
	stopped := make(chan struct{})
	go func() { stop(); close(stopped) }()
	for !f.stopping(t) {
		time.Sleep(time.Millisecond)
	}
	f.right(t, true)
	f.right(t, false)
	unblock()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("native stop did not finish")
	}
	for _, want := range []uintptr{triggerDown, triggerUp, triggerDown, triggerUp} {
		select {
		case got := <-f.events:
			if got.msg != want {
				t.Fatalf("shutdown delivered %#x, want %#x", got.msg, want)
			}
		default:
			t.Fatal("shutdown lost a button edge")
		}
	}
}

func TestTriggerNativeStuckReplayStopIsBoundedAndBlocksRearm(t *testing.T) {
	f := newNativeFixture()
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	first := true
	stop, err := startTrigger(func(int, int) {}, f.install, func(e replayEvent) bool {
		if first {
			first = false
			close(started)
			<-release
		}
		return f.inject(e)
	})
	if err != nil {
		t.Fatal(err)
	}
	q := activeReplay.Load()
	t.Cleanup(func() {
		unblock()
		stop()
		select {
		case <-q.done:
		case <-time.After(time.Second):
			t.Error("test worker remained blocked")
		}
	})
	f.right(t, true)
	f.right(t, false)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("replay did not start")
	}
	before := diagReplayStuck.Load()
	begin := time.Now()
	stop()
	if elapsed := time.Since(begin); elapsed > replayStopWait+250*time.Millisecond {
		t.Fatalf("stop took %v", elapsed)
	}
	if diagReplayStuck.Load() != before+1 || q.failure.Load() == 0 {
		t.Fatal("stop hid an unfinished native call")
	}
	select {
	case <-q.done:
		t.Fatal("reported blocked worker as finished")
	default:
	}
	next := newNativeFixture()
	if again, err := startTrigger(func(int, int) {}, next.install, next.inject); err == nil {
		again()
		t.Fatal("started another worker while the previous syscall was unfinished")
	}
}
