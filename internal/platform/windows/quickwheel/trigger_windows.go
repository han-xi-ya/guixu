package quickwheel

import (
	"errors"
	"fmt"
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
	triggerUser32  = windows.NewLazySystemDLL("user32.dll")
	triggerInstall = triggerUser32.NewProc("SetWindowsHookExW")
	triggerRemove  = triggerUser32.NewProc("UnhookWindowsHookEx")
	triggerNext    = triggerUser32.NewProc("CallNextHookEx")
	triggerPeek    = triggerUser32.NewProc("PeekMessageW")
	triggerWait    = triggerUser32.NewProc("MsgWaitForMultipleObjectsEx")
	triggerMetric  = triggerUser32.NewProc("GetSystemMetrics")
	triggerModule  = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")
	triggerActive  atomic.Pointer[triggerGesture]
	triggerProc    = windows.NewCallback(triggerHook)
)

type triggerPoint struct{ x, y int32 }

type triggerGesture struct {
	origin   triggerPoint
	deadline time.Time
	dx, dy   int64
	fired    bool
	stroke   *wheelStroke
}

// All gesture state is owned by the thread that installed WH_MOUSE_LL.
// Pass native down/move events unchanged: replaying clicks would change
// capture, ordering, and the privileges required for right-drag.
func (g *triggerGesture) input(msg uintptr, p triggerPoint, now time.Time) bool {
	switch msg {
	case triggerDown:
		g.origin, g.deadline, g.fired = p, now.Add(triggerHold), false
		if g.stroke != nil {
			g.stroke.cancel()
			g.stroke = nil
		}
	case triggerMove:
		// 空闲快路：没按键、无已唤出轮盘——移动事件与手势无关，
		// 一次判断直接放行（机主 2026-12-14 要求：鼠标移动不喂状态机）。
		if !g.fired && g.deadline.IsZero() {
			return false
		}
		if g.fired {
			g.stroke.input(wheelStrokeMove, p)
		}
		if !g.deadline.IsZero() {
			x, y := int64(p.x)-int64(g.origin.x), int64(p.y)-int64(g.origin.y)
			if x >= g.dx || x <= -g.dx || y >= g.dy || y <= -g.dy {
				g.deadline = time.Time{}
			}
		}
	case triggerUp:
		fired := g.fired
		if fired {
			g.stroke.input(wheelStrokeUp, p)
			g.stroke = nil
		}
		g.deadline, g.fired = time.Time{}, false
		// 未唤出轮盘：up 照常放行（这就是一次普通右键）。
		// 已唤出：这次右键整个归轮盘消费——吞掉 up，宿主（桌面/资源
		// 管理器）收不到完整按下+松开，就不会在轮盘位置弹出上下文菜单。
		return fired
	default:
		// A chord or wheel gesture is not a stationary right press.
		if !g.deadline.IsZero() {
			g.deadline = time.Time{}
		}
	}
	return false
}

func (g *triggerGesture) fire(now time.Time) bool {
	if g.deadline.IsZero() || now.Before(g.deadline) {
		return false
	}
	g.deadline, g.fired = time.Time{}, true
	return true
}

type triggerMouseData struct {
	point       triggerPoint
	data, flags uint32
}

// A transparent gesture window observes copies; native button events stay paired.
type wheelTarget struct {
	hwnd       uintptr
	x, y, size int32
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
			// Allow same-integrity pointer tools (including accessibility input),
			// but never launch from lower-integrity injected gestures.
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
			if m.flags&lowerIntegrityInjected == 0 && g.input(msg, m.point, time.Now()) {
				return 1
			}
		}
	}
	r, _, _ := triggerNext.Call(0, uintptr(code), msg, param)
	return r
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
	if show == nil {
		return nil, errors.New("quickwheel: missing show callback")
	}
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	ready, done := make(chan error, 1), make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)

		dx, _, _ := triggerMetric.Call(68) // SM_CXDRAG / SM_CYDRAG
		dy, _, _ := triggerMetric.Call(69)
		g := &triggerGesture{dx: max(1, int64(dx)), dy: max(1, int64(dy))}
		if !triggerActive.CompareAndSwap(nil, g) {
			ready <- errors.New("quickwheel: listener already running")
			return
		}
		defer triggerActive.Store(nil)
		module, _, _ := triggerModule.Call(0)
		hook, _, e := triggerInstall.Call(14, triggerProc, module, 0)
		if hook == 0 {
			ready <- fmt.Errorf("quickwheel: SetWindowsHookExW: %w", e)
			return
		}
		defer triggerRemove.Call(hook)
		defer func() {
			if s := currentStroke.Load(); s != nil {
				s.cancel()
			}
		}()
		ready <- nil
		for {
			timeout := uintptr(0xffffffff)
			if !g.deadline.IsZero() {
				timeout = uintptr(max(0, (time.Until(g.deadline)+time.Millisecond-1)/time.Millisecond))
			}
			r, _, _ := triggerWait.Call(1, uintptr(unsafe.Pointer(&event)), timeout, 0x04ff, 4)
			switch r {
			case 1, 258: // input available or deadline reached
				// Peek dispatches the sent low-level hook notifications.
				var msg triggerMessage
				got, _, _ := triggerPeek.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1)
				if got != 0 && msg.message == 0x12 {
					return
				}
				if g.fire(time.Now()) {
					s := &wheelStroke{last: g.origin, msg: wheelStrokeMove}
					if currentStroke.CompareAndSwap(nil, s) {
						g.stroke = s
						go func(p triggerPoint) {
							defer s.finish()
							show(int(p.x), int(p.y))
						}(g.origin)
					}
				}
			default: // stop event or wait failure
				return
			}
		}
	}()
	if err := <-ready; err != nil {
		<-done
		windows.CloseHandle(event)
		return nil, err
	}
	return sync.OnceFunc(func() {
		windows.SetEvent(event)
		<-done
		windows.CloseHandle(event)
	}), nil
}
