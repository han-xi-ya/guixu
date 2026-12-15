package quickwheel

import (
	"sync"
	"testing"
	"time"
)

// pump 把回调与消息泵合成一条串行队列：hook() 决定吞放，post() 把请求排到
// 同一队列尾部——与真机"回调与泵同线程、回调先返回"同序。注入出口换成记录器，
// 因此零系统输入。
type pump struct {
	g    *triggerGesture
	jobs []func()
	sent [][]uint32
}

func newPump(show func(int, int)) *pump {
	waitStrokeIdle()
	p := &pump{}
	g := &triggerGesture{show: show, dx: triggerMaxMove, dy: triggerMaxMove}
	g.post = func(req uintptr) {
		p.jobs = append(p.jobs, func() { g.request(req) })
	}
	g.send = func(flags ...uint32) { p.sent = append(p.sent, flags) }
	p.g = g
	return p
}

// waitStrokeIdle 等上一个用例的弹窗交接收尾：currentStroke 是包级单例，
// show() 返回后才异步清空，不等就会把新手势误判成"已有盘占手"。
func waitStrokeIdle() {
	deadline := time.Now().Add(2 * time.Second)
	for currentStroke.Load() != nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
}

// drain 跑完已排队的泵任务（阈值判定、注入都在这里发生）。
func (p *pump) drain() {
	for len(p.jobs) > 0 {
		job := p.jobs[0]
		p.jobs = p.jobs[1:]
		job()
	}
}

// event 走一次回调，随后把排到的泵任务跑完。
func (p *pump) event(msg uintptr, pt triggerPoint, now time.Time) bool {
	consumed := p.g.hook(msg, pt, now)
	p.drain()
	return consumed
}

func (p *pump) flat() []uint32 {
	var out []uint32
	for _, f := range p.sent {
		out = append(out, f...)
	}
	return out
}

var (
	pumpAt   = triggerPoint{500, 500}
	pumpJit  = triggerPoint{502, 501} // 容差内抖动
	pumpFar  = triggerPoint{500 + triggerMaxMove + 5, 500}
	pumpHold = triggerHold + time.Millisecond
)

// 长按：阈值到即唤出（松手前），抬手吞净，宿主一个右键边沿都收不到。
func TestPumpLongPressFiresAndConsumes(t *testing.T) {
	shown := make(chan triggerPoint, 2)
	p := newPump(func(x, y int) { shown <- triggerPoint{int32(x), int32(y)} })
	start := time.Unix(1, 0)
	if !p.event(triggerDown, pumpAt, start) {
		t.Fatal("right press must be taken over")
	}
	if p.g.timer == nil {
		t.Fatal("hold timer never armed")
	}
	// 静止长按：中途的移动与滚轮都不得被吞（吞移动 = 光标卡住）。
	if p.event(triggerMove, pumpJit, start) {
		t.Fatal("a jitter move inside tolerance was swallowed")
	}
	if p.event(0x020a, pumpAt, start) {
		t.Fatal("a wheel event was swallowed")
	}
	p.g.request(reqThreshold) // 真实 AfterFunc 到期只做这件事
	select {
	case got := <-shown:
		if got != pumpAt {
			t.Fatalf("wheel shown at %+v, want %+v", got, pumpAt)
		}
	case <-time.After(time.Second):
		t.Fatal("threshold did not open the wheel")
	}
	if !p.event(triggerUp, pumpAt, start.Add(pumpHold)) {
		t.Fatal("release of a fired hold must be consumed")
	}
	if len(p.sent) != 0 {
		t.Fatalf("fired hold leaked a replay to the host: %+v", p.flat())
	}
	if p.g.armed || p.g.suppressed {
		t.Fatal("gesture state not reset after release")
	}
}

// 短按：抬手早于阈值 → 单次批量交还完整一对右键（中间不可插队）。
func TestPumpShortClickReplaysOnePair(t *testing.T) {
	p := newPump(func(int, int) { t.Error("short click opened a wheel") })
	start := time.Unix(1, 0)
	p.event(triggerDown, pumpAt, start)
	if !p.event(triggerUp, pumpAt, start.Add(100*time.Millisecond)) {
		t.Fatal("taken-over release must be consumed")
	}
	if len(p.sent) != 1 || len(p.sent[0]) != 2 || p.sent[0][0] != mouseEventfRightDown || p.sent[0][1] != mouseEventfRightUp {
		t.Fatalf("short click must replay DOWN+UP in one batch, got %+v", p.sent)
	}
	if p.event(triggerUp, pumpAt, start) {
		t.Fatal("second release must pass through")
	}
}

// 右键拖拽：越阈只补一个按下，之后的移动与真实抬手原样放行（应用收尾拖拽）。
func TestPumpDragHandsBackOnce(t *testing.T) {
	opened := make(chan int, 4)
	p := newPump(func(int, int) { opened <- 1 })
	start := time.Unix(1, 0)
	p.event(triggerDown, pumpAt, start)
	if p.event(triggerMove, pumpFar, start) {
		t.Fatal("the revealing move must pass through")
	}
	if len(p.sent) != 1 || len(p.sent[0]) != 1 || p.sent[0][0] != mouseEventfRightDown {
		t.Fatalf("drag must replay only the press, got %+v", p.sent)
	}
	if p.event(triggerMove, pumpFar, start) || p.event(triggerUp, pumpFar, start) {
		t.Fatal("after hand-back, moves and the real release must pass through")
	}
	if len(p.sent) != 1 {
		t.Fatalf("drag replayed again: %+v", p.sent)
	}
	if p.g.armed {
		t.Fatal("the drag no longer owns the press")
	}
	if p.g.timer != nil && p.g.timer.Stop() {
		t.Fatal("the hold timer was not cancelled when the drag was handed back")
	}
	// 拖拽让位不得留下迟到的阈值：定时器必须已停。
	if !p.event(triggerDown, pumpAt, start) {
		t.Fatal("a new press must be taken over")
	}
	if !p.event(triggerUp, pumpAt, start.Add(50*time.Millisecond)) {
		t.Fatal("the new press must own its release")
	}
	if len(p.sent) != 2 {
		t.Fatalf("a stale drag threshold hijacked the next hold: %+v", p.sent)
	}
	select {
	case <-opened:
		t.Fatal("the handed-back drag armed a second wheel")
	default:
	}
}

// 机主实测（18:0x 构建）：快速单击后光标卡顿。根因是把移动也吞掉重投。
// 这里钉死：任何手势状态下，移动都不得被吞。
func TestPumpNeverSwallowsMoves(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(p *pump)
	}{
		{"idle", func(*pump) {}},
		{"during hold", func(p *pump) { p.event(triggerDown, pumpAt, time.Unix(1, 0)) }},
		{"during fired wheel", func(p *pump) {
			p.event(triggerDown, pumpAt, time.Unix(1, 0))
			p.g.request(reqThreshold)
		}},
		{"after a queued click", func(p *pump) {
			p.event(triggerDown, pumpAt, time.Unix(1, 0))
			p.event(triggerUp, pumpAt, time.Unix(1, 0))
		}},
		{"during a handed-back drag", func(p *pump) {
			p.event(triggerDown, pumpAt, time.Unix(1, 0))
			p.event(triggerMove, pumpFar, time.Unix(1, 0))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPump(func(int, int) {})
			tc.run(p)
			for _, pt := range []triggerPoint{{600, 600}, {700, 610}, {800, 620}} {
				if p.event(triggerMove, pt, time.Unix(2, 0)) {
					t.Fatal("a physical move was swallowed")
				}
			}
		})
	}
}

// 机主实测（18:0x 构建）：左键被卡在按下态。钉死：左/中/侧键的按下与松开
// 一律原样放行，绝不吞、绝不排队、绝不代打。
func TestPumpPassesOtherButtonsThrough(t *testing.T) {
	p := newPump(func(int, int) {})
	for _, msg := range []uintptr{leftDown, 0x0202, middleDown, 0x0208, 0x020b, 0x020c, 0x020a} {
		if p.event(msg, pumpAt, time.Unix(1, 0)) {
			t.Fatalf("button event %#x was swallowed", msg)
		}
	}
	if len(p.sent) != 0 {
		t.Fatalf("buttons must not be injected: %+v", p.flat())
	}
}

// 阈值前点左键 = 放弃这次长按：补回那一下右键，配对完整。
func TestPumpLeftClickCancelsHold(t *testing.T) {
	p := newPump(func(int, int) { t.Error("cancelled hold opened a wheel") })
	start := time.Unix(1, 0)
	p.event(triggerDown, pumpAt, start)
	if p.event(leftDown, pumpAt, start) {
		t.Fatal("left press must reach the host")
	}
	if len(p.sent) != 1 || len(p.sent[0]) != 2 {
		t.Fatalf("interrupted hold must replay a full right pair, got %+v", p.sent)
	}
	if p.g.armed {
		t.Fatal("hold still armed after a left click")
	}
	if p.event(triggerUp, pumpAt, start.Add(pumpHold)) {
		t.Fatal("the release of an abandoned press must pass through")
	}
}

// 阈值后（弹窗已出）点左键不打断：抬手仍吞净，否则原生菜单盖在弹窗上。
func TestPumpLeftClickAfterThresholdKeepsHold(t *testing.T) {
	shown := make(chan int, 2)
	p := newPump(func(int, int) { shown <- 1 })
	start := time.Unix(1, 0)
	p.event(triggerDown, pumpAt, start)
	p.g.request(reqThreshold)
	if !p.g.suppressed {
		t.Fatal("threshold did not mark the hold suppressed")
	}
	if p.event(leftDown, pumpAt, start.Add(pumpHold)) {
		t.Fatal("left press must reach the host")
	}
	if len(p.sent) != 0 {
		t.Fatalf("a fired hold must not replay right events: %+v", p.flat())
	}
	if !p.event(triggerUp, pumpAt, start.Add(pumpHold)) {
		t.Fatal("release of a fired hold must be consumed")
	}
}

// 迟到的阈值判定（少见）：抬手时才达阈值，也按长按处理，不交还右键。
func TestPumpLateThresholdStillFires(t *testing.T) {
	shown := make(chan int, 2)
	p := newPump(func(int, int) { shown <- 1 })
	start := time.Unix(1, 0)
	p.event(triggerDown, pumpAt, start)
	if !p.event(triggerUp, pumpAt, start.Add(pumpHold)) {
		t.Fatal("a late hold release must be consumed")
	}
	select {
	case <-shown:
	case <-time.After(time.Second):
		t.Fatal("late threshold did not open the wheel")
	}
	if len(p.sent) != 0 {
		t.Fatalf("late hold leaked replay: %+v", p.flat())
	}
}

// 已有弹窗占着手势时再长按：这一下按短按交还，配对完整，不叠第二个盘。
func TestPumpSecondHoldWhileWheelOpen(t *testing.T) {
	s := &wheelStroke{}
	currentStroke.Store(s)
	t.Cleanup(func() { currentStroke.CompareAndSwap(s, nil) })
	shown := make(chan int, 2)
	p := newPump(func(int, int) { shown <- 1 })
	start := time.Unix(1, 0)
	p.event(triggerDown, pumpAt, start)
	p.g.request(reqThreshold)
	select {
	case <-shown:
		t.Fatal("a second wheel opened while one was active")
	case <-time.After(200 * time.Millisecond):
	}
	if len(p.sent) != 1 || len(p.sent[0]) != 2 {
		t.Fatalf("busy hold must replay a full right pair, got %+v", p.sent)
	}
	if p.g.suppressed {
		t.Fatal("busy hold must not stay suppressed")
	}
}

// 机主实测（新构建仍复现）：唤出轮盘后再单击右键"微卡一下"。根因是钩子把
// 物理事件吞掉、再补发一对注入右键，注入要重走完整输入链才落地。这里钉死：
// 轮盘显示期间（activeWheel 非空）右键一律原样放行，既不吞、也不补发。
func TestPumpRightClickWhileWheelOpenPassesThrough(t *testing.T) {
	target := &wheelTarget{hwnd: 1, x: 600, y: 500, size: 400}
	activeWheel.Store(target)
	t.Cleanup(func() { activeWheel.CompareAndSwap(target, nil) })
	p := newPump(func(int, int) { t.Fatal("a second wheel opened") })
	start := time.Unix(1, 0)
	if p.event(triggerDown, pumpAt, start) {
		t.Fatal("a right press while the wheel is open must pass through, not be swallowed")
	}
	if p.event(triggerUp, pumpAt, start.Add(50*time.Millisecond)) {
		t.Fatal("the matching release must pass through too")
	}
	if len(p.sent) != 0 {
		t.Fatalf("no injection round-trip is allowed while the wheel is open: %+v", p.flat())
	}
	if p.g.armed || p.g.suppressed {
		t.Fatal("a pass-through press must not arm a gesture")
	}
}

// 注入必须离开调用线程（钩子/泵线程）：否则 SendInput 在钩子线程里等自己的
// 回调派发，系统要等满 LowLevelHooksTimeout（实测 ~310ms）才放行 = 光标冻一下。
// 不变式：注入被卡住时 submit 仍立即返回——证明注入不在调用线程上跑。
func TestInjectorSubmitNeverBlocks(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	in := newInjector(func(flags ...uint32) {
		if len(flags) > 0 && flags[0] == mouseEventfRightDown {
			once.Do(func() { close(entered) })
			<-release // 模拟 SendInput 在等回调派发
		}
	})
	in.submit(mouseEventfRightDown, mouseEventfRightUp) // worker 取出后卡在这里
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("worker never started injecting")
	}
	// worker 正卡在第一批；第二次 submit 必须不阻塞（入队即返回）。
	returned := make(chan struct{})
	go func() {
		in.submit(mouseEventfRightDown)
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(200 * time.Millisecond):
		close(release)
		t.Fatal("submit blocked behind a stuck injection")
	}
	close(release)
	in.close()
}

// 一批交还（DOWN+UP）必须连续、且多批严格 FIFO——注入线程上不能与其它交还
// 交错，否则宿主先收到后一批的按下、再收到前一批的抬起，配对乱掉。
func TestInjectorPreservesBatchOrder(t *testing.T) {
	got := make(chan string, 8)
	in := newInjector(func(flags ...uint32) {
		var s string
		for _, f := range flags {
			if f == mouseEventfRightDown {
				s += "D"
			} else {
				s += "U"
			}
		}
		got <- s
	})
	in.submit(mouseEventfRightDown, mouseEventfRightUp) // 第一批：完整一对
	in.submit(mouseEventfRightDown)                     // 第二批：只补按下（拖拽）
	in.close()                                          // close 排空后再收 worker
	var seq []string
	for range 2 {
		select {
		case s := <-got:
			seq = append(seq, s)
		case <-time.After(time.Second):
			t.Fatalf("missing batch, got %+v", seq)
		}
	}
	if seq[0] != "DU" || seq[1] != "D" {
		t.Fatalf("batches not FIFO/contiguous: %+v", seq)
	}
	select {
	case s := <-got:
		t.Fatalf("unexpected extra batch %q", s)
	default:
	}
}

// close 必须把已入队但尚未注入的交还排空——尤其关停时那一下按下，丢了宿主
// 就停在按住态。
func TestInjectorCloseDrainsPending(t *testing.T) {
	gate := make(chan struct{})
	var mu sync.Mutex
	var injected [][]uint32
	in := newInjector(func(flags ...uint32) {
		<-gate
		mu.Lock()
		injected = append(injected, flags)
		mu.Unlock()
	})
	in.submit(mouseEventfRightDown, mouseEventfRightUp)
	in.submit(mouseEventfRightUp) // 关停交还，排在 worker 后面
	close(gate)                   // 放行 worker
	in.close()                    // 必须等这两批都注入完才返回
	mu.Lock()
	defer mu.Unlock()
	if len(injected) != 2 {
		t.Fatalf("close dropped pending injections: %+v", injected)
	}
}

// 关停时手上还按着：必须把那一下右键交还，别把宿主留在按住态。
func TestPumpQuitReleasesHeldPress(t *testing.T) {
	p := newPump(func(int, int) {})
	p.event(triggerDown, pumpAt, time.Unix(1, 0))
	p.g.request(reqQuit)
	if len(p.sent) != 1 || len(p.sent[0]) != 2 {
		t.Fatalf("stop must hand back the held press, got %+v", p.sent)
	}
	if p.g.armed || p.g.suppressed || p.g.revealed {
		t.Fatal("stop left gesture state behind")
	}
}

// 交还必须在回调返回之后发生：回调里调 SendInput 会重入输入链直接死锁。
func TestPumpHookNeverInjectsInline(t *testing.T) {
	p := newPump(func(int, int) {})
	injecting := false
	p.g.send = func(flags ...uint32) {
		if injecting {
			t.Fatal("SendInput was called from inside the hook callback")
		}
		p.sent = append(p.sent, flags)
	}
	start := time.Unix(1, 0)
	injecting = true
	p.g.hook(triggerDown, pumpAt, start)
	p.g.hook(triggerUp, pumpAt, start) // 短按：只排队请求
	injecting = false
	p.drain() // 泵线程才注入
	if len(p.sent) != 1 || len(p.sent[0]) != 2 {
		t.Fatalf("the pair must be injected on the pump thread, got %+v", p.sent)
	}
}
