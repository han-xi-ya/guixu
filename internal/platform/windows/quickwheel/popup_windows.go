//go:build windows

package quickwheel

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

// Item is one clockwise sector, starting at twelve o'clock.
type Item struct {
	Label   string
	Path    string
	Feature string
	// Logo is artwork for entries without an executable of their own, such as a
	// hosted application; the sector falls back to a pictogram when it is nil.
	Logo     *Bitmap
	Run      func()
	Children []Item
}

var (
	popFileInfo  = syscall.NewLazyDLL("shell32.dll").NewProc("SHGetFileInfoW")
	popOLE       = syscall.NewLazyDLL("ole32.dll")
	popUser      = syscall.NewLazyDLL("user32.dll")
	popGDI       = syscall.NewLazyDLL("gdi32.dll")
	popKernel    = syscall.NewLazyDLL("kernel32.dll")
	popClass, _  = syscall.UTF16PtrFromString("Guixu.QuickWheel.Popup")
	popCallback  = syscall.NewCallback(popProc)
	popArrow     uintptr // shared IDC_ARROW; initialized once at class registration
	popSetCursor = popUser.NewProc("SetCursor")
	popRegister  = sync.OnceValue(registerPopup)
	popWindows   sync.Map // HWND -> *popup; each popup belongs to its message-loop thread
	popSessions  sync.Map // *popup -> struct{}; includes windows still being created
)

type popRect struct{ left, top, right, bottom int32 }
type popClassSpec struct {
	style                         uint32
	proc                          uintptr
	classExtra, windowExtra       int32
	instance, icon, cursor, brush uintptr
	menu, name                    *uint16
}
type popMsg struct {
	hwnd    uintptr
	msg     uint32
	w, l    uintptr
	time    uint32
	x, y    int32
	private uint32
}
type popPaint struct {
	dc              uintptr
	erase           int32
	rc              popRect
	restore, update int32
	reserved        [32]byte
}
type popup struct {
	ready                     bool // ignore transient focus changes while showing and activating
	items                     []Item
	dark                      bool
	icons                     [8]uintptr
	labels                    [8][]uint16
	size                      int
	childIcons                [8][16]uintptr
	childLabels               [8][16][]uint16
	open, childHover, pending int // indices + 1
	pinned, entered           int
	cancel                    bool
	hover                     int    // sector index + 1; zero means no selection
	hoverPrev                 int    // 上一个激活瓣（回落动画用）
	hoverT0                   uint64 // GetTickCount64 at hover change
	animT0                    uint64 // GetTickCount64 at child-ring expand
	selected                  func()
	threadDone                chan struct{} // p.loop 全部 defer 跑完后关闭：线程真正收工的信号
	closing                   atomic.Bool
	window                    atomic.Uintptr
}

func registerPopup() error {
	inst, _, _ := popKernel.NewProc("GetModuleHandleW").Call(0)
	var err error
	popArrow, _, err = popUser.NewProc("LoadCursorW").Call(0, 32512)
	if popArrow == 0 {
		return fmt.Errorf("load wheel cursor: %w", err)
	}
	c := popClassSpec{proc: popCallback, instance: inst, cursor: popArrow, name: popClass}
	if r, _, err := popUser.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&c))); r == 0 {
		return fmt.Errorf("register wheel: %w", err)
	}
	return nil
}

// Show creates a wheel at physical desktop coordinates and returns after it closes.
// The window pumps messages independently of the calling goroutine.
func Show(x, y int, items []Item) error {
	return ShowStyled(x, y, items, true)
}

// ShowStyled opens a wheel using the requested light or dark palette.
func ShowStyled(x, y int, items []Item, dark bool) error {
	session := currentStroke.Load()
	if session != nil {
		defer session.finish()
	}
	if len(items) < 1 || len(items) > 8 {
		return errors.New("wheel requires 1 to 8 items")
	}
	p := &popup{items: append([]Item(nil), items...), dark: dark, threadDone: make(chan struct{})}
	for i, item := range items {
		if len(item.Children) > 16 {
			return errors.New("wheel group exceeds 16 children")
		}
		for _, child := range item.Children {
			if len(child.Children) != 0 {
				return errors.New("wheel groups require leaf children")
			}
		}
		p.items[i].Children = append([]Item(nil), item.Children...)
	}
	popSessions.Store(p, struct{}{})
	ready := make(chan error, 1)
	go p.loop(x, y, ready, session)
	err := <-ready
	<-p.threadDone
	if p.selected != nil {
		go p.selected()
	}
	return err
}

// ClosePopup cancels both visible wheels and windows still being created,
// then waits for their native cleanup. Stop the trigger before calling it.
func ClosePopup() {
	var pending []*popup
	popSessions.Range(func(key, _ any) bool {
		p := key.(*popup)
		p.closing.Store(true)
		if h := p.window.Load(); h != 0 {
			popUser.NewProc("PostMessageW").Call(h, 0x0010, 0, 0)
		}
		pending = append(pending, p)
		return true
	})
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for _, p := range pending {
		select {
		case <-p.threadDone:
		case <-timer.C:
			return
		}
	}
}

func (p *popup) loop(x, y int, ready chan<- error, session *wheelStroke) {
	// Publish completion only after all native cleanup and UnlockOSThread.
	defer func() {
		popSessions.Delete(p)
		close(p.threadDone)
	}()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if p.closing.Load() {
		ready <- nil
		return
	}
	if err := popRegister(); err != nil {
		ready <- err
		return
	}
	dpi := popUser.NewProc("SetThreadDpiAwarenessContext")
	if dpi.Find() == nil {
		old, _, _ := dpi.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2
		if old != 0 {
			defer dpi.Call(old)
		}
	}
	point := popRect{int32(x), int32(y), int32(x + 1), int32(y + 1)}
	mon, _, _ := popUser.NewProc("MonitorFromRect").Call(uintptr(unsafe.Pointer(&point)), 2)
	var info struct {
		size          uint32
		monitor, work popRect
		flags         uint32
	}
	info.size = uint32(unsafe.Sizeof(info))
	if ok, _, err := popUser.NewProc("GetMonitorInfoW").Call(mon, uintptr(unsafe.Pointer(&info))); ok == 0 {
		ready <- err
		return
	}
	w := info.work
	var dx, dy uint32
	dpiForMonitor := syscall.NewLazyDLL("shcore.dll").NewProc("GetDpiForMonitor")
	if dpiForMonitor.Find() != nil {
		dx = 96
	} else if hr, _, _ := dpiForMonitor.Call(mon, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); int32(hr) < 0 || dx == 0 {
		dx = 96
	}
	p.size = min(int((640*dx+48)/96), int(w.right-w.left), int(w.bottom-w.top))
	x = max(int(w.left), min(x-p.size/2, int(w.right)-p.size))
	y = max(int(w.top), min(y-p.size/2, int(w.bottom)-p.size))
	inst, _, _ := popKernel.NewProc("GetModuleHandleW").Call(0)
	style := uintptr(0x80088) // WS_EX_LAYERED | WS_EX_TOOLWINDOW | WS_EX_TOPMOST
	if session != nil {
		style |= 0x08080020 // NOACTIVATE | LAYERED | TRANSPARENT
	}
	h, _, err := popUser.NewProc("CreateWindowExW").Call(style, uintptr(unsafe.Pointer(popClass)), 0, 0x80000000, uintptr(x), uintptr(y), uintptr(p.size), uintptr(p.size), 0, 0, inst, 0)
	if h == 0 {
		ready <- fmt.Errorf("create wheel: %w", err)
		return
	}
	p.window.Store(h)
	defer p.window.Store(0)
	if p.closing.Load() {
		popUser.NewProc("DestroyWindow").Call(h)
		ready <- nil
		return
	}
	region, _, err := popGDI.NewProc("CreateEllipticRgn").Call(0, 0, uintptr(p.size), uintptr(p.size))
	if region != 0 {
		var ok uintptr
		ok, _, err = popUser.NewProc("SetWindowRgn").Call(h, region, 0)
		if ok == 0 {
			popGDI.NewProc("DeleteObject").Call(region)
			region = 0
		}
	}
	if region == 0 {
		popUser.NewProc("DestroyWindow").Call(h)
		ready <- fmt.Errorf("shape wheel: %w", err)
		return
	}
	// Shell icon handlers require a COM apartment on the calling thread.
	comReady := false
	popUser.NewProc("SetLayeredWindowAttributes").Call(h, 0x010203, 255, 1)
	for _, item := range p.items {
		hasPath := item.Path != ""
		for _, child := range item.Children {
			hasPath = hasPath || child.Path != ""
		}
		if hasPath {
			hr, _, _ := popOLE.NewProc("CoInitializeEx").Call(0, 2)
			comReady = int32(hr) >= 0 || uint32(hr) == 0x80010106
			if int32(hr) >= 0 {
				defer popOLE.NewProc("CoUninitialize").Call()
			}
			break
		}
	}
	for i, item := range p.items {
		p.labels[i] = utf16.Encode([]rune(item.Label))
		p.icons[i] = sectorIcon(item, comReady)
		if p.icons[i] != 0 {
			defer popUser.NewProc("DestroyIcon").Call(p.icons[i])
		}
		for j, child := range item.Children {
			p.childLabels[i][j] = utf16.Encode([]rune(child.Label))
			if icon := sectorIcon(child, comReady); icon != 0 {
				p.childIcons[i][j] = icon
				defer popUser.NewProc("DestroyIcon").Call(icon)
			}
		}
	}
	popWindows.Store(h, p)
	if session != nil {
		popUser.NewProc("ShowWindow").Call(h, 4) // SW_SHOWNOACTIVATE
	} else {
		popUser.NewProc("ShowWindow").Call(h, 5)
		popUser.NewProc("SetForegroundWindow").Call(h)
		popUser.NewProc("SetFocus").Call(h)
		popUser.NewProc("SetCapture").Call(h)
		popSetCursor.Call(popArrow) // capture suppresses normal WM_SETCURSOR delivery
	}
	target := &wheelTarget{h, int32(x), int32(y), int32(p.size), p.threadDone}
	p.ready = true
	defer activeWheel.CompareAndSwap(target, nil)
	if session != nil {
		session.attach(target)
		defer session.detach(target)
	}
	popUser.NewProc("UpdateWindow").Call(h)
	activeWheel.Store(target)
	var m popMsg
	for {
		r, _, _ := popUser.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		popUser.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&m)))
		popUser.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&m)))
	}
	ready <- nil
}

// appIcon returns an owned small shell icon, or zero for label-only items.
func appIcon(path string) uintptr {
	if path == "" {
		return 0
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0
	}
	var info struct {
		icon       uintptr
		index      int32
		attributes uint32
		display    [260]uint16
		kind       [80]uint16
	}
	if ok, _, _ := popFileInfo.Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), 0x100); ok == 0 {
		return 0
	}
	return info.icon
}

// capAngles returns unwrapped clockwise radians from twelve o'clock.
func capAngles(parent, count, slot, total int) (float64, float64) {
	step := 2 * math.Pi / float64(total)
	// 每员 27°，13 员内留对侧缺口；≥14 员钳到整圆（16 员=22.5°/瓣，
	// 标签弦宽仍有 79 设计单位，三字名全显）。
	span := min(2*math.Pi, max(step, float64(count)*27*math.Pi/180))
	start := (float64(parent)+0.5)*step - span/2
	return start + float64(slot)*span/float64(count), start + float64(slot+1)*span/float64(count)
}

func (p *popup) hit(x, y int) (main, child int, cancel bool) {
	r := float64(p.size) / 2
	dx, dy := float64(x)-r, float64(y)-r
	d := math.Hypot(dx, dy) * 256 / r
	a := math.Atan2(dx, -dy)
	if a < 0 {
		a += 2 * math.Pi
	}
	if p.open != 0 && d >= 169 && d <= 249 {
		n := len(p.items[p.open-1].Children)
		start, _ := capAngles(p.open-1, n, 0, len(p.items))
		_, end := capAngles(p.open-1, n, n-1, len(p.items))
		offset := math.Mod(a-start+2*math.Pi, 2*math.Pi)
		if offset < end-start {
			return p.open, 1 + min(n-1, int(offset*float64(n)/(end-start))), false
		}
	}
	outer := 174.0
	if p.open != 0 {
		outer = 170
	}
	if d >= 70 && d <= outer {
		return 1 + int(a/(2*math.Pi)*float64(len(p.items)))%len(p.items), 0, false
	}
	return 0, 0, d > 251
}

const (
	releaseTimer = 90 // group timers use slots 1..8
	animTimer    = 91 // child-ring expand animation tick
	hoverTimer   = 92 // active-petal grow/shrink animation tick
)

// hoverEase 是激活瓣外扩的 0..1 缓动进度（90ms）。
func (p *popup) hoverEase() float64 {
	if p.hoverT0 == 0 {
		return 1
	}
	tk, _, _ := popKernel.NewProc("GetTickCount64").Call()
	t := float64(int64(tk)-int64(p.hoverT0)) / 90
	switch {
	case t >= 1:
		return 1
	case t <= 0:
		return 0
	}
	return 1 - math.Pow(1-t, 3)
}

// expandAnim 启动子环展开过渡：16ms 心跳重绘直到 140ms 走完。
func (p *popup) expandAnim(h uintptr) {
	tk, _, _ := popKernel.NewProc("GetTickCount64").Call()
	p.animT0 = uint64(tk)
	popUser.NewProc("SetTimer").Call(h, animTimer, 16, 0)
}

func (p *popup) stopAnim(h uintptr) {
	p.animT0 = 0
	popUser.NewProc("KillTimer").Call(h, animTimer)
}

func (p *popup) stopTimer(h uintptr) {
	if p.pending != 0 {
		popUser.NewProc("KillTimer").Call(h, uintptr(p.pending))
		p.pending = 0
	}
}

func (p *popup) move(h uintptr, x, y int) {
	main, child, cancel := p.hit(x, y)
	group := main
	if group != 0 && len(p.items[group-1].Children) == 0 {
		group = 0
	}
	if p.open != 0 && main != 0 && main != p.open {
		// Wide caps can overhang a neighboring sector in the gap between the
		// main ring and the child ring. Do not switch the open cap while the
		// pointer crosses that gap on the way to a child. Inside the main ring
		// the pointer is on a real sector, so hovering another group must switch.
		r := float64(p.size) / 2
		dx, dy := float64(x)-r, float64(y)-r
		d := math.Hypot(dx, dy) * 256 / r
		if d > 161 && d < 169 {
			n := len(p.items[p.open-1].Children)
			start, _ := capAngles(p.open-1, n, 0, len(p.items))
			_, end := capAngles(p.open-1, n, n-1, len(p.items))
			a := math.Atan2(dx, -dy)
			if math.Mod(a-start+4*math.Pi, 2*math.Pi) < end-start {
				group = p.open
			}
		}
	}
	if group != p.entered {
		p.entered = group
		p.stopTimer(h)
		if group != 0 && group != p.open {
			p.pending = group
			popUser.NewProc("SetTimer").Call(h, uintptr(group), 120, 0)
		} else if group == 0 && p.open != p.pinned {
			p.pending = releaseTimer
			popUser.NewProc("SetTimer").Call(h, releaseTimer, 180, 0)
		}
	}
	if main == p.hover && child == p.childHover && cancel == p.cancel {
		return
	}
	if main != p.hover {
		p.hoverPrev = p.hover
		tk, _, _ := popKernel.NewProc("GetTickCount64").Call()
		p.hoverT0 = uint64(tk)
		popUser.NewProc("SetTimer").Call(h, hoverTimer, 16, 0)
	}
	p.hover, p.childHover, p.cancel = main, child, cancel
	popUser.NewProc("InvalidateRect").Call(h, 0, 0)
}

func popProc(h, msg, w, l uintptr) uintptr {
	if v, ok := popWindows.Load(h); ok {
		p := v.(*popup)
		switch msg {
		case 0x0020: // WM_SETCURSOR
			if uint16(l) == 1 { // HTCLIENT
				popSetCursor.Call(popArrow)
				return 1
			}
		case 0x000f: // WM_PAINT
			var ps popPaint
			dc, _, _ := popUser.NewProc("BeginPaint").Call(h, uintptr(unsafe.Pointer(&ps)))
			p.draw(dc)
			popUser.NewProc("EndPaint").Call(h, uintptr(unsafe.Pointer(&ps)))
			return 0
		case 0x0200, wheelStrokeMove:
			p.move(h, int(int16(l)), int(int16(l>>16)))
			return 0
		case 0x0113: // WM_TIMER: expand only the still-hovered group
			if w == animTimer {
				if childEase(p) < 1 {
					popUser.NewProc("InvalidateRect").Call(h, 0, 0)
				} else {
					popUser.NewProc("KillTimer").Call(h, animTimer)
				}
				return 0
			}
			if w == hoverTimer {
				if p.hoverEase() < 1 {
					popUser.NewProc("InvalidateRect").Call(h, 0, 0)
				} else {
					popUser.NewProc("KillTimer").Call(h, hoverTimer)
				}
				return 0
			}
			if p.pending != 0 && uintptr(p.pending) == w {
				p.stopTimer(h)
				if w == releaseTimer {
					p.open = p.pinned
				} else {
					p.open = int(w)
				}
				if p.open != 0 {
					p.expandAnim(h)
				} else {
					p.stopAnim(h)
				}
				popUser.NewProc("InvalidateRect").Call(h, 0, 0)
			}
			return 0
		case wheelStrokeUp:
			popUser.NewProc("SetWindowLongW").Call(h, ^uintptr(19), 0x80088)
			popUser.NewProc("SetWindowPos").Call(h, 0, 0, 0, 0, 0, 0x37)
			popUser.NewProc("SetForegroundWindow").Call(h)
			popUser.NewProc("SetFocus").Call(h)
			popUser.NewProc("SetCapture").Call(h)
			popSetCursor.Call(popArrow)
			return 0
		case 0x0204, 0x0205: // WM_RBUTTONDOWN/UP
			// 轮盘开着时再按右键：钩子已吞掉物理事件、交还一对注入右键。这对
			// 注入因本窗持有鼠标捕获而落到这里。若放任 DefWindowProc，它会在
			// WM_RBUTTONUP 里 ReleaseCapture（拆掉悬停跟踪赖以工作的捕获）并走
			// 一遍上下文菜单往返——表现为"再单击右键微卡"。直接吞掉。
			return 0
		case 0x0202:
			i, j, _ := p.hit(int(int16(l)), int(int16(l>>16)))
			if j > 0 {
				p.selected = p.items[i-1].Children[j-1].Run
			} else if i > 0 {
				if len(p.items[i-1].Children) != 0 {
					p.stopTimer(h)
					if p.pinned == i {
						p.pinned = 0
					} else {
						p.pinned = i
					}
					p.open, p.entered, p.hover, p.childHover, p.cancel = p.pinned, i, i, 0, false
					if p.open != 0 {
						p.expandAnim(h)
					}
					popUser.NewProc("InvalidateRect").Call(h, 0, 0)
					return 0
				}
				p.selected = p.items[i-1].Run
			}
			popUser.NewProc("DestroyWindow").Call(h)
			return 0
		case 0x0100, 0x0008, 0x0006: // Escape, WM_KILLFOCUS, WA_INACTIVE
			if msg == 0x0100 && w == 27 && p.open != 0 {
				p.stopTimer(h)
				p.stopAnim(h)
				p.open, p.pinned, p.childHover = 0, 0, 0
				popUser.NewProc("InvalidateRect").Call(h, 0, 0)
				return 0
			}
			if p.ready && (msg == 8 || msg == 0x100 && w == 27 || msg == 6 && uint16(w) == 0) {
				popUser.NewProc("DestroyWindow").Call(h)
				return 0
			}
		case 0x0082: // WM_NCDESTROY
			popWindows.Delete(h)
			popUser.NewProc("PostQuitMessage").Call(0)
		}
	}
	r, _, _ := popUser.NewProc("DefWindowProcW").Call(h, msg, w, l)
	return r
}

func (p *popup) draw(dc uintptr) {
	paintWheel(dc, p)
}
