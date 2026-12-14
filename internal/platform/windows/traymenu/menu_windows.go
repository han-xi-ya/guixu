//go:build windows

// Package traymenu 画一个托盘右键用的自绘弹出菜单：普通顶层窗口 + GDI，
// 不依赖 user32 菜单族 API（本机被第三方 UI 改造挂钩：MENUITEMINFOW 布局
// 移位、位图槽失效、AppendMenuW 之外的路径全部不可信）。窗口机制与快捷
// 轮盘同一条已验证通路：不透明、无分层、无透明——任何 Windows 都成立。
package traymenu

import (
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"guixu/internal/platform/windows/workset"
)

var (
	user32 = syscall.NewLazyDLL("user32.dll")
	gdi32  = syscall.NewLazyDLL("gdi32.dll")
	kern32 = syscall.NewLazyDLL("kernel32.dll")

	pRegisterClass = user32.NewProc("RegisterClassW")
	pCreateWindow  = user32.NewProc("CreateWindowExW")
	pDefWindowProc = user32.NewProc("DefWindowProcW")
	pShowWindow    = user32.NewProc("ShowWindow")
	pUpdateWindow  = user32.NewProc("UpdateWindow")
	pSetForeground = user32.NewProc("SetForegroundWindow")
	pSetFocus      = user32.NewProc("SetFocus")
	pSetWindowPos  = user32.NewProc("SetWindowPos")
	pGetMessage    = user32.NewProc("GetMessageW")
	pTranslate     = user32.NewProc("TranslateMessage")
	pPeekMessage   = user32.NewProc("PeekMessageW")
	pDispatch      = user32.NewProc("DispatchMessageW")
	pPostQuit      = user32.NewProc("PostQuitMessage")
	pPostMessage   = user32.NewProc("PostMessageW")
	pDestroyWindow = user32.NewProc("DestroyWindow")
	pGetCursorPos  = user32.NewProc("GetCursorPos")
	pSetCapture    = user32.NewProc("SetCapture")
	pRelCapture    = user32.NewProc("ReleaseCapture")
	pLoadCursor    = user32.NewProc("LoadCursorW")

	pCreateFont     = gdi32.NewProc("CreateFontW")
	pSelectObject   = gdi32.NewProc("SelectObject")
	pDeleteObject   = gdi32.NewProc("DeleteObject")
	pGetTextExtent  = gdi32.NewProc("GetTextExtentPoint32W")
	pCreateCompatDC = gdi32.NewProc("CreateCompatibleDC")
	pCreateDIB      = gdi32.NewProc("CreateDIBSection")
	pDeleteDC       = gdi32.NewProc("DeleteDC")
	pStretchBlt     = gdi32.NewProc("StretchBlt")
	pSetStretchMode = gdi32.NewProc("SetStretchBltMode")
	pFillRect       = user32.NewProc("FillRect")
	pDrawText       = user32.NewProc("DrawTextW")
	pBeginPaint     = user32.NewProc("BeginPaint")
	pEndPaint       = user32.NewProc("EndPaint")
	pGetSysMetrics  = user32.NewProc("GetSystemMetrics")
	pGdiFlush       = gdi32.NewProc("GdiFlush")

	pModuleHandle = kern32.NewProc("GetModuleHandleW")
)

// Item 是一条菜单项。Sep 行忽略其余字段；Icon 为直通 RGBA（可空）。
type Item struct {
	Label        string
	Icon         []byte
	IconW, IconH int
	IconStride   int
	Sep          bool
	Run          func()
}

// Style 是菜单配色（COLORREF BGR），由装配层从当前主题取。
type Style struct {
	BG, Ink, Hover, Sep, Border, Accent, Danger, Muted uint32
}

var menus menuManager

const (
	rowH   = 34
	iconSz = 18
	padX   = 12
	gutter = 10
)

type menuState struct {
	items  []Item
	style  Style
	width  int
	height int
	hover  int // -1 无
	fonts  uintptr
	dibs   []uintptr // 每条目的 18×18 BGRA DIB
	scale  float64
	// 离屏整帧缓冲：直接画可见 DC 会让"清底→逐条画"的中间态被呈现（闪烁），
	// 与轮盘同法——画进 DIB，一次 BitBlt 原子上屏。
	buf      uintptr
	bufDC    uintptr
	session  *menuRun
	hwnd     uintptr
	selected func()
}

type wndClass struct {
	style                  uint32
	proc                   uintptr
	cbCls, cbWnd           uint32
	inst, icon, cursor, bg uintptr
	menu, cls              *uint16
}

type msg struct {
	hwnd           uintptr
	message        uint32
	wParam, lParam uintptr
	time           uint32
	ptX, ptY       int32
}

type rectS struct{ l, t, r, b int32 }

// createStruct 是 CREATESTRUCTW 的前缀（取 lParam 字段）。
type createStruct struct {
	_          [4]uintptr
	_          int32
	_          int32
	_, _, _, _ uintptr
	lParam     uintptr
}

type paintStruct struct {
	hdc       uintptr
	erase     int32 // BOOL
	rcPaint   rectS
	restore   int32 // BOOL
	incUpdate int32 // BOOL
	reserved  [32]byte
}

var (
	procCB    uintptr
	className = "Guixu.TrayMenu"
)

// menuManager 串行化菜单创建与退出：关闭期间创建的窗口也必须交回原线程拆除。
type menuManager struct {
	mu      sync.Mutex
	closing bool
	active  *menuRun
}

type menuRun struct {
	owner *menuManager
	stop  chan struct{}
	done  chan struct{}
	hwnd  uintptr // 由 owner.mu 保护
}

// Show 在光标附近弹出菜单。选中项只在窗口、GDI、消息环全部拆除且
// UnlockOSThread 后执行；同时只允许一个菜单，Close 后不再接受新菜单。
func Show(items []Item, style Style) {
	menus.show(func(s *menuRun) func() { return run(items, style, s) })
}

func (m *menuManager) show(run func(*menuRun) func()) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closing || m.active != nil {
		return false
	}
	s := &menuRun{owner: m, stop: make(chan struct{}), done: make(chan struct{})}
	m.active = s
	go func() {
		runtime.LockOSThread()
		action := run(s)
		runtime.UnlockOSThread()
		m.mu.Lock()
		m.active = nil
		closing := m.closing
		close(s.done)
		m.mu.Unlock()
		if action != nil && !closing {
			action()
		}
	}()
	return true
}

// Close 禁止后续 Show，通知当前菜单在它的原生线程关闭，并等待资源和
// 线程绑定释放。可重复、并发调用；菜单回调中也可调用。
func Close() { menus.close() }

func (m *menuManager) close() {
	m.mu.Lock()
	s := m.active
	if !m.closing {
		m.closing = true
		if s != nil {
			close(s.stop)
			if s.hwnd != 0 {
				pPostMessage.Call(s.hwnd, 0x0010, 0, 0) // WM_CLOSE，原线程 DestroyWindow
			}
		}
	}
	m.mu.Unlock()
	if s != nil {
		<-s.done
	}
}

func (s *menuRun) publishWindow(hwnd uintptr) bool {
	s.owner.mu.Lock()
	defer s.owner.mu.Unlock()
	if s.owner.closing {
		return false
	}
	s.hwnd = hwnd
	return true
}

func (s *menuRun) clearWindow() {
	s.owner.mu.Lock()
	s.hwnd = 0
	s.owner.mu.Unlock()
}

func run(items []Item, style Style, session *menuRun) func() {
	select {
	case <-session.stop:
		return nil
	default:
	}
	st := &menuState{items: items, style: style, hover: -1, session: session}
	defer func() {
		if st.hwnd != 0 {
			pDestroyWindow.Call(st.hwnd)
		}
		// 关闭若发生在进入 GetMessage 前，DestroyWindow 留下的 WM_QUIT
		// 也要吃掉，不能污染 UnlockOSThread 后被 Go 复用的原生线程。
		var pending msg
		pPeekMessage.Call(uintptr(unsafe.Pointer(&pending)), 0, 0x0012, 0x0012, 1)
		current.Store(nil)
		for _, hb := range st.dibs {
			if hb != 0 {
				pDeleteObject.Call(hb)
			}
		}
		if st.buf != 0 {
			pDeleteObject.Call(st.buf)
			pDeleteDC.Call(st.bufDC)
		}
		if st.fonts != 0 {
			pDeleteObject.Call(st.fonts)
		}
		workset.Trim()
	}()
	st.scale = 1
	if dx, _, _ := pGetSysMetrics.Call(88); dx > 96 { // SM_CXVIRTUALSCREEN 无关；用 DPI：GetDpiForSystem
		st.scale = 1
	}
	if dpi, _, _ := user32.NewProc("GetDpiForSystem").Call(); dpi >= 96 {
		st.scale = float64(dpi) / 96
	}
	face, _ := syscall.UTF16PtrFromString("Microsoft YaHei UI")
	h := int32(15 * st.scale)
	st.fonts, _, _ = pCreateFont.Call(uintptr(-h), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(face)))

	// 量宽 + 建图标 DIB
	tw := 0
	for _, it := range items {
		if it.Sep {
			continue
		}
		u := utf16.Encode([]rune(it.Label))
		var sz struct{ x, y int32 }
		mem, _, _ := pCreateCompatDC.Call(0)
		prev, _, _ := pSelectObject.Call(mem, st.fonts)
		pGetTextExtent.Call(mem, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)), uintptr(unsafe.Pointer(&sz)))
		pSelectObject.Call(mem, prev)
		pDeleteDC.Call(mem)
		if int(sz.x) > tw {
			tw = int(sz.x)
		}
	}
	st.width = int(float64(padX*2+int(iconSz)+gutter+tw+8) * st.scale)
	if st.width < 140 {
		st.width = int(140 * st.scale)
	}
	st.height = int(float64(len(items)*rowH+2) * st.scale)
	st.dibs = make([]uintptr, len(items))
	for i := range items {
		st.dibs[i] = iconDIB(items[i], int(iconSz*st.scale))
	}

	// 位置：光标处向上展开（托盘在屏底）
	var pt struct{ x, y int32 }
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	x := int(pt.x) - st.width/2
	y := int(pt.y) - st.height - int(6*st.scale)
	if sw, _, _ := pGetSysMetrics.Call(78); sw > 0 { // SM_CXFULLSCREEN 粗钳制
		if x+st.width > int(sw) {
			x = int(sw) - st.width - 4
		}
	}
	if x < 0 {
		x = 4
	}
	if y < 0 {
		y = int(pt.y) + int(24*st.scale)
	}

	if procCB == 0 {
		procCB = syscall.NewCallback(wndProc)
	}
	inst, _, _ := pModuleHandle.Call(0)
	cname, _ := syscall.UTF16PtrFromString(className)
	wc := wndClass{proc: procCB, inst: inst, cursor: arrow(), cls: cname}
	// 第二次起注册必然失败（类已存在）——不能 return，直接复用旧类。
	pRegisterClass.Call(uintptr(unsafe.Pointer(&wc)))
	current.Store(st)
	// current 在 DestroyWindow 返回之后清空，销毁期间回调仍能读取状态。
	// 与快捷轮盘同机制：WS_EX_LAYERED + 色键 + GDI 直绘——本机 DWM 对后台
	// 进程的普通窗口不合成（PrintWindow 有画面、WindowFromPoint 摸不到），
	// 分层色键窗则正常显示（轮盘已长期验证）。
	hwnd, _, _ := pCreateWindow.Call(0x8|0x80|0x80000, uintptr(unsafe.Pointer(cname)), 0, uintptr(0x80000000),
		uintptr(x), uintptr(y), uintptr(st.width), uintptr(st.height), 0, 0, inst, 0)
	st.hwnd = hwnd
	if hwnd == 0 || !session.publishWindow(hwnd) {
		return nil
	}
	user32.NewProc("SetLayeredWindowAttributes").Call(hwnd, 0x010203, 255, 1) // LWA_COLORKEY
	// 已注册过类的路径：CreateWindow 拿不到 st 作 lpParam？——lpParam 恒传，
	// WM_NCCREATE 里取。
	pShowWindow.Call(hwnd, 5) // SW_SHOW
	pSetForeground.Call(hwnd) // 拿到前台：点外面 → WM_KILLFOCUS → 关
	pSetFocus.Call(hwnd)
	pUpdateWindow.Call(hwnd)
	var m msg
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslate.Call(uintptr(unsafe.Pointer(&m)))
		pDispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
	return st.selected
}

func arrow() uintptr {
	h, _, _ := pLoadCursor.Call(0, 32512)
	return h
}

// iconDIB 把 RGBA 图标缩成 size×size 的 BGRA DIB（盒降采样 + alpha 直通）。
func iconDIB(it Item, size int) uintptr {
	if it.Sep || len(it.Icon) == 0 || it.IconW < 2 || size < 2 {
		return 0
	}
	var bi struct {
		size          uint32
		w, h          int32
		planes, bitsx uint16
		comp          uint32
		_             [20]byte
	}
	bi.size, bi.w, bi.h, bi.planes, bi.bitsx = 40, int32(size), -int32(size), 1, 32
	mem, _, _ := pCreateCompatDC.Call(0)
	var bits *byte
	hb, _, _ := pCreateDIB.Call(mem, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	pDeleteDC.Call(mem)
	if hb == 0 || bits == nil {
		return 0
	}
	out := unsafe.Slice(bits, size*size*4)
	side, stride := it.IconW, it.IconStride
	if stride == 0 {
		stride = side * 4
	}
	for y := range size {
		for x := range size {
			x0, y0 := x*side/size, y*side/size
			x1, y1 := max((x+1)*side/size, x0+1), max((y+1)*side/size, y0+1)
			var r, g, b, a uint32
			var n int
			for sy := y0; sy < y1 && sy < it.IconH; sy++ {
				row := it.Icon[sy*stride:]
				for sx := x0; sx < x1 && sx < side; sx++ {
					p := row[sx*4:]
					al := uint32(p[3])
					r += uint32(p[0]) * al
					g += uint32(p[1]) * al
					b += uint32(p[2]) * al
					a += al
					n++
				}
			}
			o := (y*size + x) * 4
			if a == 0 || n == 0 {
				out[o], out[o+1], out[o+2], out[o+3] = 0, 0, 0, 0
				continue
			}
			out[o] = byte(b / a)
			out[o+1] = byte(g / a)
			out[o+2] = byte(r / a)
			out[o+3] = byte(a / uint32(n))
		}
	}
	pGdiFlush.Call()
	return hb
}

// current 是全局唯一菜单状态（open 标志保证同时只有一个）——用包级变量
// 而非 GWLP_USERDATA，避免 uintptr↔Pointer 往返与 GC 可见性问题。
var current atomic.Pointer[menuState]

func wndProc(h, m, w, l uintptr) uintptr {
	switch m {
	case 0x0081: // WM_NCCREATE
		r, _, _ := pDefWindowProc.Call(h, m, w, l)
		return r
	case 0x000F: // WM_PAINT
		var ps paintStruct
		dc, _, _ := pBeginPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
		paint(dc, current.Load())
		pEndPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
		return 0
	case 0x0200: // WM_MOUSEMOVE
		st := current.Load()
		row := st.rowAt(int(int16(l)), int(int16(l>>16)))
		if row != st.hover {
			st.hover = row
			user32.NewProc("InvalidateRect").Call(h, 0, 0)
		}
		return 0
	case 0x0201: // WM_LBUTTONDOWN：capture 已在，忽略
		return 0
	case 0x0202: // WM_LBUTTONUP：内外都收——内=执行该项，外=纯关闭
		st := current.Load()
		pRelCapture.Call()
		if st != nil {
			if row := st.rowAt(int(int16(l)), int(int16(l>>16))); row >= 0 {
				st.selected = st.items[row].Run
			}
		}
		pDestroyWindow.Call(h)
		return 0
	case 0x003E: // WM_CANCELMODE：capture 被系统收回 → 一并关闭
		pDestroyWindow.Call(h)
		return 0
	case 0x0206: // WM_MOUSELEAVE
		if st := current.Load(); st.hover != -1 {
			st.hover = -1
			user32.NewProc("InvalidateRect").Call(h, 0, 0)
		}
		return 0
	case 0x0100: // WM_KEYDOWN
		if w == 27 { // Esc
			pDestroyWindow.Call(h)
		}
		return 0
	case 0x0008: // WM_KILLFOCUS：点外面即关
		pDestroyWindow.Call(h)
		return 0
	case 0x0014: // WM_ERASEBKGND：整帧在 WM_PAINT 画
		return 1
	case 0x0010: // WM_CLOSE：退出请求由菜单线程执行销毁
		pDestroyWindow.Call(h)
		return 0
	case 0x0002: // WM_DESTROY
		if st := current.Load(); st != nil {
			st.hwnd = 0
			st.session.clearWindow()
		}
		pPostQuit.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProc.Call(h, m, w, l)
	return r
}

func (st *menuState) rowAt(x, y int) int {
	_ = x
	h := int(st.scale)
	y -= h
	if y < 0 {
		return -1
	}
	rh := int(rowH * st.scale)
	i := y / rh
	if i >= len(st.items) {
		return -1
	}
	if st.items[i].Sep {
		return -1
	}
	return i
}

func paint(dc uintptr, st *menuState) {
	if st.buf == 0 {
		var bi struct {
			size          uint32
			w, h          int32
			planes, bitsx uint16
			comp          uint32
			_             [20]byte
		}
		bi.size, bi.w, bi.h, bi.planes, bi.bitsx = 40, int32(st.width), -int32(st.height), 1, 32
		mem, _, _ := pCreateCompatDC.Call(dc)
		var bits uintptr
		hb, _, _ := pCreateDIB.Call(mem, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
		if hb != 0 {
			st.buf, st.bufDC = hb, mem
		} else {
			pDeleteDC.Call(mem)
		}
	}
	if st.buf != 0 {
		prev, _, _ := pSelectObject.Call(st.bufDC, st.buf)
		drawMenu(st.bufDC, st)
		pGdiFlush.Call()
		// 必须在还原 prev 之前拷贝——bufDC 换回 1×1 单色位图后 StretchBlt
		// 拷的是空图（surface_windows 同款雷，这次自己埋回来了）。
		pStretchBlt.Call(dc, 0, 0, uintptr(st.width), uintptr(st.height), st.bufDC, 0, 0, uintptr(st.width), uintptr(st.height), 0x00CC0020)
		pSelectObject.Call(st.bufDC, prev)
		return
	}
	drawMenu(dc, st)
}

func drawMenu(dc uintptr, st *menuState) {
	pal := st.style
	rh := int(rowH * st.scale)
	// 面板底（圆角由窗口 region 裁，这里铺方角即可）
	br, _, _ := gdi32.NewProc("CreateSolidBrush").Call(uintptr(pal.BG))
	rc := rectS{0, 0, int32(st.width), int32(st.height)}
	pFillRect.Call(dc, uintptr(unsafe.Pointer(&rc)), br)
	pDeleteObject.Call(br)
	// 1px 描边
	pen, _, _ := gdi32.NewProc("CreatePen").Call(0, 1, uintptr(pal.Border))
	prevPen, _, _ := pSelectObject.Call(dc, pen)
	nullBr, _, _ := gdi32.NewProc("GetStockObject").Call(5)
	prevBr, _, _ := pSelectObject.Call(dc, nullBr)
	gdi32.NewProc("Rectangle").Call(dc, 0, 0, uintptr(st.width), uintptr(st.height))
	pSelectObject.Call(dc, prevBr)
	pSelectObject.Call(dc, prevPen)
	pDeleteObject.Call(pen)
	prev, _, _ := pSelectObject.Call(dc, st.fonts)
	gdi32.NewProc("SetBkMode").Call(dc, 1)
	isz := int(iconSz * st.scale)
	off := int(st.scale)
	for i, it := range st.items {
		top := off + i*rh
		switch {
		case it.Sep:
			sb, _, _ := gdi32.NewProc("CreateSolidBrush").Call(uintptr(pal.Sep))
			r := rectS{int32(float64(padX * st.scale)), int32(top + rh/2), int32(float64(st.width) - float64(padX*st.scale)), int32(top + rh/2 + 1)}
			pFillRect.Call(dc, uintptr(unsafe.Pointer(&r)), sb)
			pDeleteObject.Call(sb)
			continue
		}
		if i == st.hover {
			hb, _, _ := gdi32.NewProc("CreateSolidBrush").Call(uintptr(pal.Hover))
			r := rectS{int32(off), int32(top + 2), int32(st.width - off), int32(top + rh - 2)}
			pFillRect.Call(dc, uintptr(unsafe.Pointer(&r)), hb)
			pDeleteObject.Call(hb)
			ab, _, _ := gdi32.NewProc("CreateSolidBrush").Call(uintptr(pal.Accent))
			bar := int(3 * st.scale)
			rr := rectS{int32(off), int32(top + 7), int32(off + bar), int32(top + rh - 7)}
			pFillRect.Call(dc, uintptr(unsafe.Pointer(&rr)), ab)
			pDeleteObject.Call(ab)
		}
		if st.dibs[i] != 0 {
			mem, _, _ := pCreateCompatDC.Call(dc)
			src, _, _ := pSelectObject.Call(mem, st.dibs[i])
			pSetStretchMode.Call(dc, 4) // HALFTONE
			pStretchBlt.Call(dc, uintptr(int(float64(padX*st.scale))+int(3*st.scale)), uintptr(top+(rh-isz)/2), uintptr(isz), uintptr(isz),
				mem, 0, 0, uintptr(isz), uintptr(isz), 0x00CC0020)
			pSelectObject.Call(mem, src)
			pDeleteDC.Call(mem)
		}
		u := utf16.Encode([]rune(it.Label))
		ink := pal.Ink
		if it.Label == "退出归墟" {
			ink = pal.Danger
		}
		gdi32.NewProc("SetTextColor").Call(dc, uintptr(ink))
		rc := rectS{int32(float64(padX*st.scale) + float64(isz) + float64(gutter*st.scale)), int32(top), int32(float64(st.width) - float64(padX*st.scale)), int32(top + rh)}
		pDrawText.Call(dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)), uintptr(unsafe.Pointer(&rc)), 0x0224) // DT_LEFT|DT_VCENTER|DT_SINGLELINE
	}
	pSelectObject.Call(dc, prev)
}
