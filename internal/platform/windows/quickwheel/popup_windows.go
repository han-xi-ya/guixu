//go:build windows

package quickwheel

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"syscall"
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
	childIcons                [8][8]uintptr
	childLabels               [8][8][]uint16
	open, childHover, pending int // indices + 1
	pinned, entered           int
	cancel                    bool
	hover                     int // sector index + 1; zero means no selection
	selected                  func()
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
	if err := popRegister(); err != nil {
		return err
	}
	p := &popup{items: append([]Item(nil), items...), dark: dark}
	for i, item := range items {
		if len(item.Children) > 8 {
			return errors.New("wheel group exceeds 8 children")
		}
		for _, child := range item.Children {
			if len(child.Children) != 0 {
				return errors.New("wheel groups require leaf children")
			}
		}
		p.items[i].Children = append([]Item(nil), item.Children...)
	}
	ready := make(chan error, 1)
	go p.loop(x, y, ready, session)
	return <-ready
}

func (p *popup) loop(x, y int, ready chan<- error, session *wheelStroke) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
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
	p.size = min(int((512*dx+48)/96), int(w.right-w.left), int(w.bottom-w.top))
	x = max(int(w.left), min(x-p.size/2, int(w.right)-p.size))
	y = max(int(w.top), min(y-p.size/2, int(w.bottom)-p.size))
	inst, _, _ := popKernel.NewProc("GetModuleHandleW").Call(0)
	// 定案（机主授权换设计）：不用 WS_EX_LAYERED——本机分层窗两条透明通路
	// （ULW alpha、GDI+色键）实测全灭。普通窗口 + 任意区域裁剪：
	// 窗形=花瓣∪子环∪中心盘，缝与盘外根本不存在像素，任何 Windows 都成立。
	style := uintptr(0x88) // WS_EX_TOOLWINDOW | WS_EX_TOPMOST
	if session != nil {
		style |= 0x080020 // NOACTIVATE | TRANSPARENT
	}
	h, _, err := popUser.NewProc("CreateWindowExW").Call(style, uintptr(unsafe.Pointer(popClass)), 0, 0x80000000, uintptr(x), uintptr(y), uintptr(p.size), uintptr(p.size), 0, 0, inst, 0)
	if h == 0 {
		ready <- fmt.Errorf("create wheel: %w", err)
		return
	}
	if !p.updateShape(h) {
		popUser.NewProc("DestroyWindow").Call(h)
		ready <- fmt.Errorf("shape wheel: %w", err)
		return
	}
	// Shell icon handlers require a COM apartment on the calling thread.
	comReady := false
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
	target := &wheelTarget{h, int32(x), int32(y), int32(p.size)}
	activeWheel.Store(target)
	p.ready = true
	defer activeWheel.CompareAndSwap(target, nil)
	if session != nil {
		session.attach(target)
		defer session.detach(target)
	}
	popUser.NewProc("UpdateWindow").Call(h)
	var m popMsg
	for {
		r, _, _ := popUser.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		popUser.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&m)))
		popUser.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&m)))
	}
	if p.selected != nil {
		go p.selected()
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
	span := min(math.Pi, max(step, float64(count)*24*math.Pi/180))
	start := (float64(parent)+0.5)*step - span/2
	return start + float64(slot)*span/float64(count), start + float64(slot+1)*span/float64(count)
}

// updateShape 把窗形裁剪成"花瓣∪子环∪中心盘"的并集区域：
// 每瓣用内外双弧多边形近似（各 12 段），GDI 区域并集无 alpha 依赖。
// 状态变化（hover/open/childHover）后重设；返回是否成功。
func (p *popup) updateShape(h uintptr) bool {
	s := float64(p.size) / 512
	ctr := float64(p.size) / 2
	base, _, _ := popGDI.NewProc("CreateEllipticRgn").Call(uintptr(ctr-hubR*s), uintptr(ctr-hubR*s), uintptr(ctr+hubR*s), uintptr(ctr+hubR*s))
	if base == 0 {
		return false
	}
	add := func(ri, ro, a0, a1 float64) {
		const seg = 12
		var pts [2 * (seg + 1)]struct{ x, y int32 }
		n := 0
		for i := 0; i <= seg; i++ {
			a := a0 + (a1-a0)*float64(i)/seg
			pts[n] = struct{ x, y int32 }{int32(math.Round(ctr + ri*s*math.Sin(a))), int32(math.Round(ctr - ri*s*math.Cos(a)))}
			n++
		}
		for i := seg; i >= 0; i-- {
			a := a0 + (a1-a0)*float64(i)/seg
			pts[n] = struct{ x, y int32 }{int32(math.Round(ctr + ro*s*math.Sin(a))), int32(math.Round(ctr - ro*s*math.Cos(a)))}
			n++
		}
		rg, _, _ := popGDI.NewProc("CreatePolygonRgn").Call(uintptr(unsafe.Pointer(&pts[0])), uintptr(n), 1)
		if rg != 0 {
			popGDI.NewProc("CombineRgn").Call(base, base, rg, 2) // RGN_OR
			popGDI.NewProc("DeleteObject").Call(rg)
		}
	}
	step := 2 * math.Pi / float64(len(p.items))
	active := p.hover
	if active == 0 {
		active = p.open
	}
	for i := range p.items {
		ri, ro := petalRI, petalRO
		if i+1 == active {
			ro = petalRA
		}
		half := step / 2
		if len(p.items) == 1 {
			add(ri, ro, 0, 2*math.Pi)
			continue
		}
		mid := (float64(i) + 0.5) * step
		add(ri, ro, mid-half+padMain, mid+half-padMain)
	}
	open := p.open > 0 && p.open <= len(p.items) && len(p.items[p.open-1].Children) > 0
	if open {
		n := len(p.items[p.open-1].Children)
		for j := range n {
			a0, a1 := capAngles(p.open-1, n, j, len(p.items))
			ri, ro := childRI, childRO
			if j+1 == p.childHover {
				ro = childRA
			}
			add(ri, ro, a0+padChild, a1-padChild)
		}
	}
	ok, _, err := popUser.NewProc("SetWindowRgn").Call(h, base, 0)
	if ok == 0 {
		popGDI.NewProc("DeleteObject").Call(base)
		lastULWError.Store(err.Error())
		return false
	}
	return true
}

func (p *popup) hit(x, y int) (main, child int, cancel bool) {
	r := float64(p.size) / 2
	dx, dy := float64(x)-r, float64(y)-r
	d := math.Hypot(dx, dy) * 256 / r
	a := math.Atan2(dx, -dy)
	if a < 0 {
		a += 2 * math.Pi
	}
	// 悬空画法命中分层（2026-12-14 机主实测两轮修正后的口径）：
	// 主瓣带 78..165 永远按角度判条目（展开与否同式——上一版把展开态的
	// 主瓣判成无归属，分组在手底下自收）；展开态环间冷隙（165..170）
	// 仍归父组；子环角带 170..240 按 cap 判，带内落空=无归属；
	// 取消边界维持旧口径 244。未展开：主环外即取消。
	if d >= petalRI && d <= petalRA {
		return 1 + int(a/(2*math.Pi)*float64(len(p.items)))%len(p.items), 0, false
	}
	if p.open != 0 {
		if d > petalRA && d < 170 {
			return p.open, 0, false
		}
		if d >= 170 && d <= 240 {
			n := len(p.items[p.open-1].Children)
			start, _ := capAngles(p.open-1, n, 0, len(p.items))
			_, end := capAngles(p.open-1, n, n-1, len(p.items))
			offset := math.Mod(a-start+2*math.Pi, 2*math.Pi)
			if offset < end-start {
				return p.open, 1 + min(n-1, int(offset*float64(n)/(end-start))), false
			}
			return 0, 0, false
		}
		return 0, 0, d > 244
	}
	return 0, 0, d > discCancel
}

const (
	discCancel   = 170.0 // closed wheel: beyond the petal band is "away"
	releaseTimer = 9
)

const _ = 0 // group timers use slots 1..8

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
		// Wide caps can overhang a neighboring sector. Crossing it on the
		// way to a child must not collapse the cap under the pointer.
		n := len(p.items[p.open-1].Children)
		start, _ := capAngles(p.open-1, n, 0, len(p.items))
		_, end := capAngles(p.open-1, n, n-1, len(p.items))
		r := float64(p.size) / 2
		a := math.Atan2(float64(x)-r, r-float64(y))
		if math.Mod(a-start+4*math.Pi, 2*math.Pi) < end-start {
			group = p.open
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
	p.hover, p.childHover, p.cancel = main, child, cancel
	p.updateShape(h)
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
		case 0x000f: // WM_PAINT：老轮盘实证通路——直接画 BeginPaint 窗口 DC
			var ps popPaint
			dc, _, _ := popUser.NewProc("BeginPaint").Call(h, uintptr(unsafe.Pointer(&ps)))
			paintWheelDC(dc, p)
			popUser.NewProc("EndPaint").Call(h, uintptr(unsafe.Pointer(&ps)))
			return 0
		case 0x0014: // WM_ERASEBKGND：属性模式下背景刷会盖掉 GDI 轮盘，拒了
			return 1
		case 0x0200, wheelStrokeMove:
			p.move(h, int(int16(l)), int(int16(l>>16)))
			return 0
		case 0x0113: // WM_TIMER: expand only the still-hovered group
			if p.pending != 0 && uintptr(p.pending) == w {
				p.stopTimer(h)
				if w == releaseTimer {
					p.open = p.pinned
				} else {
					p.open = int(w)
				}
				p.updateShape(h)
				popUser.NewProc("InvalidateRect").Call(h, 0, 0)
			}
			return 0
		case wheelStrokeUp:
			if probeKeep.Load() { // 探针无按键序列，合成消息不得触发选择语义
				return 0
			}
			popUser.NewProc("SetWindowLongW").Call(h, ^uintptr(19), 0x88)
			popUser.NewProc("SetWindowPos").Call(h, 0, 0, 0, 0, 0, 0x37)
			popUser.NewProc("SetForegroundWindow").Call(h)
			popUser.NewProc("SetFocus").Call(h)
			popUser.NewProc("SetCapture").Call(h)
			popSetCursor.Call(popArrow)
			return 0
		case 0x0202:
			if probeKeep.Load() { // 探针无按键，合成 WM_LBUTTONUP 不得触发选择销毁
				return 0
			}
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
					p.updateShape(h)
					popUser.NewProc("InvalidateRect").Call(h, 0, 0)
					return 0
				}
				p.selected = p.items[i-1].Run
			}
			lastKillMsg.Store(int64(msg)<<32 | int64(uint32(w)))
			popUser.NewProc("DestroyWindow").Call(h)
			return 0
		case 0x0100, 0x0008, 0x0006: // Escape, WM_KILLFOCUS, WA_INACTIVE
			if probeKeep.Load() { // 探针保活：只读验证渲染，不改生产关窗语义
				return 0
			}
			if msg == 0x0100 && w == 27 && p.open != 0 {
				p.stopTimer(h)
				p.open, p.pinned, p.childHover = 0, 0, 0
				popUser.NewProc("InvalidateRect").Call(h, 0, 0)
				return 0
			}
			if p.ready && (msg == 8 || msg == 0x100 && w == 27 || msg == 6 && uint16(w) == 0) {
				lastKillMsg.Store(int64(msg)<<32 | int64(uint32(w)))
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
