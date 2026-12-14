package quickwheel

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const triggerHold = 500 * time.Millisecond

const (
	triggerMove = 0x0200
	triggerDown = 0x0204
	triggerUp   = 0x0205
)

var (
	triggerUser32    = windows.NewLazySystemDLL("user32.dll")
	triggerInstall   = triggerUser32.NewProc("SetWindowsHookExW")
	triggerRemove    = triggerUser32.NewProc("UnhookWindowsHookEx")
	triggerNext      = triggerUser32.NewProc("CallNextHookEx")
	triggerPeek      = triggerUser32.NewProc("PeekMessageW")
	triggerGet       = triggerUser32.NewProc("GetMessageW")
	triggerTranslate = triggerUser32.NewProc("TranslateMessage")
	triggerDispatch  = triggerUser32.NewProc("DispatchMessageW")
	triggerPost      = triggerUser32.NewProc("PostThreadMessageW")
	triggerSetTimer  = triggerUser32.NewProc("SetTimer")
	triggerKillTimer = triggerUser32.NewProc("KillTimer")
	triggerMetric    = triggerUser32.NewProc("GetSystemMetrics")
	triggerModule    = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")
	triggerSendInput = triggerUser32.NewProc("SendInput")
	triggerActive    atomic.Pointer[triggerGesture]
	triggerProc      = windows.NewCallback(triggerHook)
)

// injectFail 累计 SendInput 丢单数（诊断面）。
var injectFail atomic.Int64

// 钩子实况计数（诊断面）：事件是否真的进了状态机、循环是否活着。
var (
	diagDowns         atomic.Int64
	diagUps           atomic.Int64
	diagFires         atomic.Int64
	diagInjects       atomic.Int64
	diagLoop          atomic.Int64 // 1 = 钩子线程消息循环在跑
	diagLoopExit      atomic.Int64 // 0=正常停止 1=WM_QUIT -1=GetMessage 失败 -2=SetTimer 失败
	diagReplayFailure atomic.Int32
	diagReplayDropped atomic.Int64
	diagReplayStuck   atomic.Int64
	activeReplay      atomic.Pointer[replayQueue]
)

// Diag 返回钩子一行实况，轮盘页直接可见。
func Diag() string {
	live := "死"
	if diagLoop.Load() == 1 {
		live = "活"
	}
	exit := ""
	if diagLoop.Load() != 1 {
		switch r := diagLoopExit.Load(); r {
		case 0:
			exit = "·退出原因:停止"
		case 1:
			exit = "·退出原因:WM_QUIT"
		default:
			exit = fmt.Sprintf("·退出原因:消息循环=%d", r)
		}
	}
	pending := int64(0)
	if q := activeReplay.Load(); q != nil {
		pending = q.count.Load()
	}
	replay := "正常"
	switch diagReplayFailure.Load() {
	case replayFull:
		replay = "队列已满，轮盘暂停、鼠标放行；关闭再开启轮盘重试"
	case replayExpired:
		replay = "回放超时，轮盘暂停、鼠标放行；关闭再开启轮盘重试"
	case replayStopTimeout:
		replay = "关停超时，原生调用未结束"
	case replayRejected:
		replay = "系统拒绝注入，轮盘暂停、鼠标放行；关闭再开启轮盘重试"
	}
	return fmt.Sprintf("钩子按下 %d · 松开 %d · 触发 %d · 交还 %d · 注入失败 %d · 循环 %s%s · 回放排队 %d · %s · 取消 %d · 关停超时 %d",
		diagDowns.Load(), diagUps.Load(), diagFires.Load(), diagInjects.Load(), injectFail.Load(), live, exit, pending, replay, diagReplayDropped.Load(), diagReplayStuck.Load())
}

type triggerPoint struct{ x, y int32 }

type triggerGesture struct {
	origin   triggerPoint
	deadline time.Time
	dx, dy   int64
	fired    bool
	stroke   *wheelStroke
	// pending owns the physical press; replayed means DOWN was queued.
	pending  bool
	replayed bool
	timer    uintptr // thread timer; native hook thread only
	replay   func(replayEvent)
	queue    *replayQueue
	stopping bool
}

// All gesture state is owned by the thread that installed WH_MOUSE_LL.
//
// 接管模型（机主 2026-12-14 实测否决"只吞 up"：宿主停在"右键未按完"的
// 错觉里，左键会补出上下文菜单）：
//
//	down   → 吞掉，开始计时（宿主此刻什么都没收到）
//	up     → 轮盘已唤出：吞掉，整次右键归轮盘消费——宿主收不到任何
//	         一边配对的消息，不会弹菜单；未唤出：合成 down(+拖拽时)+up
//	         完整配对还回去，普通右键/右键拖拽行为不变
//	move   → 超过拖拽阈值（还没到长按点）：先合成 down 把拖拽交还宿主
//	其他   → 同上先交还，再原样放行
//
// 合成事件带 LLMHF_INJECTED 标记，钩子对它只做放行，绝不再当手势。
func (g *triggerGesture) input(msg uintptr, p triggerPoint, now time.Time) bool {
	switch msg {
	case triggerDown:
		diagDowns.Add(1)
		g.origin, g.deadline, g.fired = p, now.Add(triggerHold), false
		g.pending, g.replayed = true, false
		if g.stroke != nil {
			g.stroke.cancel()
			g.stroke = nil
		}
		return true // 按下先接管：宿主在配对完整前什么都收不到
	case triggerMove:
		// 空闲快路：没按键、无已唤出轮盘——移动事件与手势无关。
		if !g.fired && g.deadline.IsZero() {
			return false
		}
		if g.fired {
			g.stroke.input(wheelStrokeMove, p)
			return false
		}
		if !g.deadline.IsZero() {
			x, y := int64(p.x)-int64(g.origin.x), int64(p.y)-int64(g.origin.y)
			if x >= g.dx || x <= -g.dx || y >= g.dy || y <= -g.dy {
				// 拖出判定阈值：这不是 stationary 长按，把 down 交还宿主，
				// 右键拖拽（资源管理器移动文件等）继续成立。
				g.deadline = time.Time{}
				g.replayDown()
			}
		}
		return false
	case triggerUp:
		diagUps.Add(1)
		switch {
		case g.fired:
			g.stroke.input(wheelStrokeUp, p)
			g.stroke = nil
			g.deadline, g.fired = time.Time{}, false
			g.pending = false
			return true // 整次右键归轮盘消费：宿主没有配对消息，不弹菜单
		case g.pending:
			// Both short clicks and handed-back drags use the same ordered
			// queue. A physical up could otherwise overtake the queued down.
			g.replayDown()
			g.emit(triggerUp, p)
			g.releaseState()
			return true
		default:
			g.releaseState()
			return false
		}
	default:
		// A chord or wheel gesture is not a stationary right press.
		if !g.deadline.IsZero() {
			g.deadline = time.Time{}
			g.replayDown()
		}
		return false
	}
}

// releaseState 清掉本次按压的接管状态（不动 stroke）。
func (g *triggerGesture) releaseState() {
	g.pending, g.replayed = false, false
	g.deadline, g.fired = time.Time{}, false
}

func (g *triggerGesture) emit(msg uintptr, point triggerPoint) {
	g.replay(replayEvent{msg: msg, point: point})
}

// handle runs on the hook thread and never waits for injection: see
// mustFollowQueue for which events are queued behind a handed-back press and
// which reach the host directly.
func (g *triggerGesture) handle(e replayEvent, now time.Time) bool {
	if g.queue == nil {
		return g.input(e.msg, e.point, now)
	}
	if g.queue.count.Load() != 0 && !g.queue.healthy(now) {
		// Fail-open: the injection chain is stuck, so nothing we queue can land
		// either. Let the physical event through untouched — the hook must
		// never be why the mouse stopped responding — and give up the press.
		g.queue.notePassedRelease(e)
		g.releaseState()
		return false
	}
	if g.stopping {
		// Draining: never arm a new hold, but keep the host's button order.
		if g.queue.count.Load() != 0 && e.msg != triggerMove {
			g.replay(e)
			if g.queue.failure.Load() == 0 {
				return true
			}
		}
		g.queue.notePassedRelease(e)
		return false
	}
	consume := g.input(e.msg, e.point, now)
	if !consume && g.mustFollowQueue(e) {
		g.replay(e)
		consume = true
	}
	if g.queue.failure.Load() != 0 {
		g.releaseState()
		g.queue.notePassedRelease(e)
		return false
	}
	if !consume {
		g.queue.notePassedRelease(e)
	}
	return consume
}

// mustFollowQueue reports whether e would overtake a queued button edge.
//
// While the gesture still owns the press, everything after a handed-back DOWN
// follows it, so the drag keeps its origin and path (adjacent moves coalesce).
// Once the press is finished its queued pair is self-contained: MOVES pass
// straight through — swallowing them is what froze the cursor while the
// injection chain was slow — and a fresh RIGHTDOWN reaches the state machine so
// the next hold still arms during a backlog (a fired hold consumes both of its
// own edges, so the host is left with no unmatched press). Only the remaining
// button edges queue behind the pending pair, so the host can neither lose a
// release nor see a stray one.
func (g *triggerGesture) mustFollowQueue(e replayEvent) bool {
	if g.queue.count.Load() == 0 {
		return false
	}
	if g.pending {
		return g.replayed
	}
	return e.msg != triggerMove && e.msg != triggerDown
}

// replayDown 把被接管的按下交还宿主（拖拽/连按场景）。
func (g *triggerGesture) replayDown() {
	if g.pending && !g.replayed {
		g.replayed = true
		g.emit(triggerDown, g.origin)
	}
}

func (g *triggerGesture) fire(now time.Time) bool {
	if g.deadline.IsZero() || now.Before(g.deadline) {
		return false
	}
	if g.queue != nil && !g.queue.healthy(now) {
		g.releaseState()
		return false
	}
	g.deadline, g.fired = time.Time{}, true
	diagFires.Add(1)
	return true
}

type triggerMouseData struct {
	point       triggerPoint
	data, flags uint32
	ts          uint32
	extra       uintptr
}

// injectTag 写进自家注入事件的 dwExtraInfo。钩子只跳"自己人"——
// 本机输入栈（驱动/改造软件）送的事件也可能带 LLMHF_INJECTED，
// 一律跳过会把长按手势整个废掉（机主实测"又不灵了"即此故）。
const injectTag = 0x475857484C

// A transparent gesture window observes copies; native button events stay paired.
type wheelTarget struct {
	hwnd       uintptr
	x, y, size int32
	done       chan struct{} // 弹窗消息线程收工时关闭
}

var activeWheel atomic.Pointer[wheelTarget]
var postWheelMouse = triggerUser32.NewProc("PostMessageW")

const (
	wheelStrokeMove = 0x8000 + 70
	wheelStrokeUp   = 0x8000 + 71
)

var currentStroke atomic.Pointer[wheelStroke]

// Serialize attachment with release so a quick flick during window creation
// is delivered exactly once, even when no window existed on button-up.
type wheelStroke struct {
	mu        sync.Mutex
	target    *wheelTarget
	last      triggerPoint
	msg       uintptr
	cancelled bool
}

func (s *wheelStroke) post() {
	if t := s.target; t != nil {
		if s.cancelled {
			postWheelMouse.Call(t.hwnd, 0x10, 0, 0)
		} else if s.msg != 0 {
			// Saturate distant releases rather than wrapping into a sector.
			x := uint16(max(-32768, min(32767, int64(s.last.x)-int64(t.x))))
			y := uint16(max(-32768, min(32767, int64(s.last.y)-int64(t.y))))
			postWheelMouse.Call(t.hwnd, s.msg, 0, uintptr(x)|uintptr(y)<<16)
		}
	}
}

func (s *wheelStroke) input(msg uintptr, p triggerPoint) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.cancelled && s.msg != wheelStrokeUp {
		s.last, s.msg = p, msg
		s.post()
	}
}

func (s *wheelStroke) attach(t *wheelTarget) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.target = t
	s.post()
}

func (s *wheelStroke) detach(t *wheelTarget) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.target == t {
		s.target = nil
	}
}

func (s *wheelStroke) cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancelled = true
	s.post()
}

func (s *wheelStroke) finish() { currentStroke.CompareAndSwap(s, nil) }

func triggerHook(code int32, msg, param uintptr) uintptr {
	if code == 0 {
		if g := triggerActive.Load(); g != nil {
			// param 是钩子传进来的 MSLLHOOKSTRUCT*（uintptr 形态）。
			// 走"取变量地址再解引用"的惯用法：位级等价，且 vet 认可
			// （直接 unsafe.Pointer(param) 会被 unsafeptr 判成生命周期误用）。
			m := *(**triggerMouseData)(unsafe.Pointer(&param))
			// Only our own replay bypasses the gesture state machine.
			if m.extra != injectTag {
				consume := g.handle(replayEvent{msg, m.point, m.data}, time.Now())
				g.updateTimer()
				if consume {
					return 1
				}
			}
			const lowerIntegrityInjected = 0x02 // LLMHF_LOWER_IL_INJECTED
			if m.flags&lowerIntegrityInjected == 0 && msg == 0x201 {
				if target := activeWheel.Load(); target != nil {
					x, y := int64(m.point.x-target.x), int64(m.point.y-target.y)
					r := int64(target.size) / 2
					if (x-r)*(x-r)+(y-r)*(y-r) >= r*r {
						postWheelMouse.Call(target.hwnd, 0x0010, 0, 0) // dismiss without consuming the outside click
					}
				}
			}
		}
	}
	r, _, _ := triggerNext.Call(0, uintptr(code), msg, param)
	return r
}

// A thread timer wakes GetMessage even when the pointer stays completely still.
// Keep gesture state, cancellation and timer delivery on the hook's own thread.
func (g *triggerGesture) updateTimer() {
	if g.deadline.IsZero() {
		if g.timer != 0 {
			triggerKillTimer.Call(0, g.timer)
			g.timer = 0
		}
		return
	}
	if g.timer == 0 {
		delay := max(1, (time.Until(g.deadline)+time.Millisecond-1)/time.Millisecond)
		g.timer, _, _ = triggerSetTimer.Call(0, 0, uintptr(delay), 0)
		if g.timer == 0 {
			diagLoopExit.Store(-2)
			g.deadline = time.Time{}
			g.replayDown()
		}
	}
}

type triggerMessage struct {
	window         uintptr
	message        uint32
	wParam, lParam uintptr
	timestamp      uint32
	point          triggerPoint
	private        uint32
}

// Start installs a process-wide right-hold listener. show runs outside the
// hook thread and receives physical screen coordinates (which can be negative).
func Start(show func(x, y int)) (func(), error) {
	return startTrigger(show, installTriggerHook, injectMouse)
}

func installTriggerHook(*triggerGesture) (func(), error) {
	module, _, _ := triggerModule.Call(0)
	hook, _, err := triggerInstall.Call(14, triggerProc, module, 0)
	if hook == 0 {
		return nil, fmt.Errorf("quickwheel: SetWindowsHookExW: %w", err)
	}
	return func() { triggerRemove.Call(hook) }, nil
}

// The native binding is replaceable by a message-only test window; gesture
// handling, timers, popup handoff and shutdown still use this one message loop.
func startTrigger(show func(int, int), install func(*triggerGesture) (func(), error), inject func(replayEvent) bool) (func(), error) {
	if show == nil {
		return nil, errors.New("quickwheel: missing show callback")
	}
	var thread uint32
	ready, done := make(chan error, 1), make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		thread = windows.GetCurrentThreadId()
		// Create the queue before publishing readiness; stop can post immediately.
		var msg triggerMessage
		triggerPeek.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 0)

		dx, _, _ := triggerMetric.Call(68) // SM_CXDRAG / SM_CYDRAG
		dy, _, _ := triggerMetric.Call(69)
		g := &triggerGesture{dx: max(1, int64(dx)), dy: max(1, int64(dy))}
		if !triggerActive.CompareAndSwap(nil, g) {
			ready <- errors.New("quickwheel: listener already running")
			return
		}
		defer triggerActive.Store(nil)
		if previous := activeReplay.Load(); previous != nil {
			select {
			case <-previous.done:
			default:
				ready <- errors.New("quickwheel: 前一回放线程仍未结束，暂不能重新启用")
				return
			}
		}
		replay := newReplayQueue(inject)
		activeReplay.Store(replay)
		g.replay, g.queue = replay.enqueue, replay
		defer func() { // Unhook is registered later and runs before this join.
			if replay.close() {
				activeReplay.CompareAndSwap(replay, nil)
			} else {
				diagReplayStuck.Add(1)
				fmt.Fprintln(os.Stderr, "guixu: 轮盘输入回放关停超过 500ms；原生调用仍未结束")
			}
		}()
		remove, err := install(g)
		if err != nil {
			ready <- err
			return
		}
		defer remove()
		defer func() {
			g.deadline = time.Time{}
			g.updateTimer()
		}()
		defer func() {
			if s := currentStroke.Load(); s != nil {
				s.cancel()
			}
		}()
		diagLoopExit.Store(0)
		diagReplayFailure.Store(0)
		diagLoop.Store(1)
		defer diagLoop.Store(0)
		var stopTimer uintptr
		defer func() {
			if stopTimer != 0 {
				triggerKillTimer.Call(0, stopTimer)
			}
		}()
		ready <- nil
		for {
			r, _, _ := triggerGet.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(r) <= 0 {
				if int32(r) < 0 {
					diagLoopExit.Store(-1)
				} else {
					diagLoopExit.Store(1)
				}
				return
			}
			if msg.message == 0x8000+72 {
				g.stopping = true
				replay.stopBy = time.Now().Add(replayStopWait)
				if g.pending && !g.fired {
					g.replayDown()
				}
				g.releaseState()
				g.updateTimer()
				if replay.count.Load() == 0 || !replay.healthy(time.Now()) {
					return
				}
				stopTimer, _, _ = triggerSetTimer.Call(0, 0, 10, 0)
				if stopTimer == 0 {
					replay.mu.Lock()
					replay.failLocked(replayStopTimeout)
					replay.mu.Unlock()
					return
				}
				continue
			}
			if msg.message == 0x0113 && stopTimer != 0 && msg.wParam == stopTimer {
				if replay.count.Load() == 0 || !replay.healthy(time.Now()) {
					return
				}
				continue
			}
			if msg.message == 0x0113 && msg.wParam == g.timer { // WM_TIMER
				fired := g.fire(time.Now())
				g.updateTimer()
				if !fired {
					continue
				}
				s := &wheelStroke{last: g.origin, msg: wheelStrokeMove}
				if currentStroke.CompareAndSwap(nil, s) {
					g.stroke = s
					go func(p triggerPoint) {
						defer s.finish()
						show(int(p.x), int(p.y))
					}(g.origin)
				} else {
					// Another popup owns the gesture; return this press to its host.
					g.fired = false
					g.replayDown()
				}
			}
			triggerTranslate.Call(uintptr(unsafe.Pointer(&msg)))
			triggerDispatch.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}()
	if err := <-ready; err != nil {
		<-done
		return nil, err
	}
	return sync.OnceFunc(func() {
		select {
		case <-done:
			return
		default:
		}
		triggerPost.Call(uintptr(thread), 0x8000+72, 0, 0) // drain while the native loop keeps pumping
		<-done
	}), nil
}
