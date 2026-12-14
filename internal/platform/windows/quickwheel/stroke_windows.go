package quickwheel

import (
	"sync"
	"sync/atomic"
)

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
