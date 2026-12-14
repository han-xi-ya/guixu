package quickwheel

import (
	"sync"
	"testing"
	"time"
)

// blockedReplay returns a queue whose worker is parked inside the first
// injection (one RIGHTDOWN handed back for an earlier click), so tests observe
// behaviour while a backlog exists.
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
	seed := replayEvent{msg: triggerDown, point: triggerPoint{10, 10}}
	q.enqueue(seed)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("test sink did not start")
	}
	return q, unblock, events
}

func wantEvents(t *testing.T, got <-chan replayEvent, want ...replayEvent) {
	t.Helper()
	for _, w := range want {
		select {
		case e := <-got:
			if e != w {
				t.Fatalf("host got %+v, want %+v", e, w)
			}
		case <-time.After(time.Second):
			t.Fatalf("host never received %+v", w)
		}
	}
	select {
	case e := <-got:
		t.Fatalf("host got an extra event %+v", e)
	default:
	}
}

func TestReplayStaleInputFailsOpenAndBalancesLateClicks(t *testing.T) {
	q, unblock, events := blockedReplay(t)
	g := &triggerGesture{dx: 4, dy: 4, replay: q.enqueue, queue: q}
	now := time.Now().Add(replayMaxAge + time.Millisecond)
	for _, msg := range []uintptr{triggerMove, 0x0201, 0x0202, triggerDown, triggerUp} {
		if g.handle(replayEvent{msg: msg, point: triggerPoint{20, 20}}, now) {
			t.Fatal("stalled replay consumed physical input")
		}
	}
	if g.fire(now.Add(triggerHold)) || q.failure.Load() != replayExpired {
		t.Fatal("stalled replay armed a wheel or failed for the wrong reason")
	}
	unblock()
	if !q.close() {
		t.Fatal("recovered sink did not close")
	}
	// The already-entered DOWN cannot be cancelled: balance it once it lands,
	// and never play the discarded user clicks at their old positions.
	wantEvents(t, events, replayEvent{msg: triggerDown, point: triggerPoint{10, 10}}, replayEvent{msg: triggerUp})
}

// 机主实测回归：短按交还的回放还在队列里时，后续移动必须原样经过——把 MOVE
// 吞掉重投正是"光标突然卡住"的成因，而且被吞的 MOVE 让队列永不排空，200ms
// 预算必然触发，长按就此失效。按钮边沿仍排队，宿主配对不乱。
func TestQueuedClickNeverSwallowsLaterMoves(t *testing.T) {
	q, unblock, events := blockedReplay(t)
	g := &triggerGesture{dx: 4, dy: 4, replay: q.enqueue, queue: q}
	now := time.Now()
	if !g.handle(replayEvent{msg: triggerDown, point: triggerPoint{30, 30}}, now) {
		t.Fatal("right press not taken over")
	}
	if !g.handle(replayEvent{msg: triggerUp, point: triggerPoint{30, 30}}, now) {
		t.Fatal("short click release not consumed")
	}
	for _, p := range []triggerPoint{{40, 40}, {50, 45}, {60, 50}} {
		if g.handle(replayEvent{msg: triggerMove, point: p}, now) {
			t.Fatal("a move after a finished press was swallowed")
		}
	}
	// 积压期间的下一次长按照常武装，并归轮盘消费（不交还宿主）。
	if !g.handle(replayEvent{msg: triggerDown, point: triggerPoint{70, 70}}, now) {
		t.Fatal("a fresh press during a backlog did not arm a hold")
	}
	unblock()
	deadline := time.Now().Add(2 * time.Second)
	for q.count.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if q.count.Load() != 0 || q.failure.Load() != 0 {
		t.Fatalf("backlog did not drain cleanly: count=%d failure=%d", q.count.Load(), q.failure.Load())
	}
	if !g.fire(now.Add(triggerHold)) {
		t.Fatal("a hold begun during a healthy backlog did not fire")
	}
	if !q.close() {
		t.Fatal("replay did not drain")
	}
	// 只有前一次点击交还宿主（成对）；唤出轮盘的那次一个边沿都不漏。
	wantEvents(t, events,
		replayEvent{msg: triggerDown, point: triggerPoint{10, 10}}, // in-flight seed
		replayEvent{msg: triggerDown, point: triggerPoint{30, 30}},
		replayEvent{msg: triggerUp, point: triggerPoint{30, 30}})
}

// 积压期间的其它按钮边沿排在待放行的右键配对之后：宿主既不会丢掉松开
// （卡在按住态），也不会看到颠倒的顺序。
func TestQueuedPairKeepsLaterButtonEdgesOrdered(t *testing.T) {
	q, unblock, events := blockedReplay(t)
	g := &triggerGesture{dx: 4, dy: 4, replay: q.enqueue, queue: q}
	now := time.Now()
	g.handle(replayEvent{msg: triggerDown, point: triggerPoint{30, 30}}, now)
	g.handle(replayEvent{msg: triggerUp, point: triggerPoint{30, 30}}, now)
	for _, msg := range []uintptr{0x0201, 0x0202} {
		if !g.handle(replayEvent{msg: msg, point: triggerPoint{32, 32}}, now) {
			t.Fatalf("edge %#x reached the host ahead of the queued pair", msg)
		}
	}
	unblock()
	if !q.close() {
		t.Fatal("replay did not drain")
	}
	wantEvents(t, events,
		replayEvent{msg: triggerDown, point: triggerPoint{10, 10}},
		replayEvent{msg: triggerDown, point: triggerPoint{30, 30}},
		replayEvent{msg: triggerUp, point: triggerPoint{30, 30}},
		replayEvent{msg: 0x0201, point: triggerPoint{32, 32}},
		replayEvent{msg: 0x0202, point: triggerPoint{32, 32}})
}

// 外部瞬时阻塞不该把轮盘禁用到来年：积压排空后必须自愈。
func TestReplayHealsAfterTransientBlock(t *testing.T) {
	slow := make(chan struct{})
	q := newReplayQueue(func(replayEvent) bool {
		<-slow
		return true
	})
	g := &triggerGesture{replay: q.enqueue, queue: q}
	q.enqueue(replayEvent{msg: triggerDown})
	if g.handle(replayEvent{msg: triggerUp}, time.Now().Add(replayMaxAge+time.Millisecond)) {
		t.Fatal("stale backlog consumed a release")
	}
	if q.failure.Load() != replayExpired {
		t.Fatalf("stale backlog did not fail open: %d", q.failure.Load())
	}
	close(slow)
	deadline := time.Now().Add(2 * time.Second)
	for q.failure.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if q.failure.Load() != 0 {
		t.Fatal("replay stayed disabled after the backlog drained")
	}
	if !g.handle(replayEvent{msg: triggerDown, point: triggerPoint{5, 5}}, time.Now()) {
		t.Fatal("wheel did not take gestures over again after healing")
	}
	if !q.close() {
		t.Fatal("replay did not stop")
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
	wantEvents(t, events,
		replayEvent{msg: triggerDown, point: triggerPoint{10, 10}},
		replayEvent{msg: triggerMove, point: triggerPoint{999, 20}},
		replayEvent{msg: 0x020a, data: 120 << 16},
		replayEvent{msg: triggerMove, point: triggerPoint{1999, 30}},
		replayEvent{msg: triggerUp})
}

// 注入被系统拒绝：那条按下根本没落地，所以既不补发松开（宿主没拿到按下，
// 补发就是凭空一次点击），也必须停止接管后续手势。
func TestReplayRejectedInjectionLeavesNoPhantomRelease(t *testing.T) {
	var sent []replayEvent
	var mu sync.Mutex
	q := newReplayQueue(func(e replayEvent) bool {
		mu.Lock()
		sent = append(sent, e)
		mu.Unlock()
		return false
	})
	q.enqueue(replayEvent{msg: triggerDown, point: triggerPoint{8, 8}})
	if !q.close() {
		t.Fatal("rejected replay did not stop")
	}
	if q.failure.Load() != replayRejected {
		t.Fatalf("rejection not recorded: %d", q.failure.Load())
	}
	g := &triggerGesture{dx: 4, dy: 4, replay: q.enqueue, queue: q}
	if g.fire(time.Now().Add(triggerHold)) {
		t.Fatal("rejected injection still armed a wheel")
	}
}

// 关停必须边排空回放边泵消息：worker 卡住时钩子线程不能停在 join 里。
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
	go func() {
		stop()
		close(stopped)
	}()
	for !f.stopping(t) {
		time.Sleep(time.Millisecond)
	}
	// 关停已决定：新的按下不得再唤出轮盘，但仍要成对交还宿主。
	f.send(t, triggerDown, triggerPoint{400, 400})
	f.send(t, triggerUp, triggerPoint{400, 400})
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

// 回放线程卡在原生调用里时，stop 必须有界返回、如实报告"未结束"，
// 并且在前一 worker 收工前拒绝重新启用（否则两个 worker 抢同一条注入链）。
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
		t.Fatal("reported a blocked worker as finished")
	default:
	}
	next := newNativeFixture()
	if again, err := startTrigger(func(int, int) {}, next.install, next.inject); err == nil {
		again()
		t.Fatal("started another worker while the previous syscall was unfinished")
	}
}
