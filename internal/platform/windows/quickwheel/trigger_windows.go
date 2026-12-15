package quickwheel

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 识别策略沿用 hanxi quickmenu/mousetrap 的实证结论（该机主日用、且注释里记着
// 踩过的坑）：吞按不放、短按整对回放、阈值即弹、拖拽只补按下、其余一律放行。
//
// 三条铁律（违反任何一条都会把系统输入链搞死，归墟 2026-12-14 实测踩过）：
//
//  1. 注入绝不能在"装钩子的那条线程"上做——低级钩子回调由系统发消息派发回
//     装钩线程；若该线程正卡在 SendInput 里，回调无法执行，系统要等满
//     LowLevelHooksTimeout（实测 ~310ms）才放行，期间物理移动全排队 = 光标
//     冻一下（机主实测"抬手后移动卡一下"即此）。回调与泵线程只投递请求，
//     真正的 SendInput 交给独立注入线程。
//  2. 除"本次接管的那一下右键"外，任何事件都不吞、不排队：移动只比较坐标。
//     吞移动 = 光标卡住；把左键按下排队、真实松开却先走 = 左键卡在按住态。
//  3. 一次交还必须是**单次 SendInput 批量**发完 DOWN+UP，中间没有窗口可被插队。
const triggerHold = 450 * time.Millisecond

// 位移容差：hanxi 实证值。系统 SM_CXDRAG 常为 4px，手抖一下就取消长按，
// 现场表现为"长按唤不出轮盘"。
const triggerMaxMove = 16

const (
	triggerMove = 0x0200
	triggerDown = 0x0204
	triggerUp   = 0x0205
	leftDown    = 0x0201
	middleDown  = 0x0207
	xDown       = 0x020b
)

// 泵线程请求（WM_APP 的 wParam）。
const (
	reqRightClick = iota + 1 // 回放完整右键（短按交还原生菜单）
	reqRightDown             // 只回放按下（拖拽成形，交还应用自己收尾）
	reqThreshold             // 按住已达阈值：弹窗（松手前就出现）
	reqQuit                  // 收尾：把手上的按键交还后再退循环
)

const (
	wmApp  = 0x8000
	wmQuit = 0x0012
)

const (
	mouseEventfRightDown = 0x0008
	mouseEventfRightUp   = 0x0010
)

var (
	triggerUser32    = windows.NewLazySystemDLL("user32.dll")
	triggerInstall   = triggerUser32.NewProc("SetWindowsHookExW")
	triggerRemove    = triggerUser32.NewProc("UnhookWindowsHookEx")
	triggerNext      = triggerUser32.NewProc("CallNextHookEx")
	triggerGet       = triggerUser32.NewProc("GetMessageW")
	triggerTranslate = triggerUser32.NewProc("TranslateMessage")
	triggerDispatch  = triggerUser32.NewProc("DispatchMessageW")
	triggerPost      = triggerUser32.NewProc("PostThreadMessageW")
	triggerSendInput = triggerUser32.NewProc("SendInput")
	triggerMetric    = triggerUser32.NewProc("GetSystemMetrics")
	triggerModule    = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")
	triggerProc      = windows.NewCallback(triggerHook)
	triggerActive    atomic.Pointer[triggerGesture]
)

// injectFail 累计 SendInput 丢单数（诊断面）。
var injectFail atomic.Int64

// 钩子实况计数（诊断面）。
var (
	diagDowns atomic.Int64
	diagUps   atomic.Int64
	// 按下来源（定位"每秒数千次按下"是物理、外部注入，还是自家 tag 失效自激）。
	diagDownPhysical  atomic.Int64 // 无 LLMHF_INJECTED：真·物理右键
	diagDownExternal  atomic.Int64 // 带 LLMHF_INJECTED 且非自家 tag：别的软件注入
	diagDownSelf      atomic.Int64 // 带自家 tag：本应被跳过，暴增=tag 匹配失效
	diagFires         atomic.Int64
	diagInjects       atomic.Int64
	diagReplays       atomic.Int64 // 交还宿主的次数（短按/拖拽）
	diagReplayDropped atomic.Int64 // 注入队列满被丢弃的交还（罕见）
	diagLoop          atomic.Int64 // 1 = 钩子线程消息循环在跑
	diagLoopExit      atomic.Int64 // 0=正常停止 1=WM_QUIT -1=GetMessage 失败 -2=收尾超时

	// 交还往返计时（定位"日常右键单击不顺畅"）：唤醒=回调投递→泵线程取出，
	// 注入=SendInput 调用本身。两者都极小却仍卡 ⇒ 卡顿在宿主/下游，非本钩子。
	diagPostAt    atomic.Int64 // 回调投递交还请求的时刻（unixnano）
	diagWakeUs    atomic.Int64 // 最近一次唤醒延迟（微秒）
	diagSendUs    atomic.Int64 // 最近一次注入耗时（微秒）
	diagWakeMaxUs atomic.Int64
	diagSendMaxUs atomic.Int64
)

// recordWake 记录"回调投递→泵线程取出"的唤醒延迟。
func recordWake() {
	at := diagPostAt.Swap(0)
	if at == 0 {
		return
	}
	us := time.Since(time.Unix(0, at)).Microseconds()
	diagWakeUs.Store(us)
	if us > diagWakeMaxUs.Load() {
		diagWakeMaxUs.Store(us)
	}
}

// recordSend 记录一次 SendInput 交还的耗时。
func recordSend(from time.Time) {
	us := time.Since(from).Microseconds()
	diagSendUs.Store(us)
	if us > diagSendMaxUs.Load() {
		diagSendMaxUs.Store(us)
	}
}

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
	return fmt.Sprintf("按下 %d(物理%d/外部注入%d/自家%d) · 松开 %d · 触发 %d · 交还 %d · 注入失败 %d · 往返 唤醒%d/注入%dus 峰%d/%d · 循环 %s%s",
		diagDowns.Load(), diagDownPhysical.Load(), diagDownExternal.Load(), diagDownSelf.Load(),
		diagUps.Load(), diagFires.Load(), diagReplays.Load(), injectFail.Load(),
		diagWakeUs.Load(), diagSendUs.Load(), diagWakeMaxUs.Load(), diagSendMaxUs.Load(), live, exit)
}

// startDiagDump 临时诊断：交还往返延迟每次刷新时落盘一行（事件驱动，非钩子
// 热路径），供机主复现后离线判读。定位完删除。返回停止函数。
func startDiagDump() func() {
	path := filepath.Join(os.TempDir(), "guixu-wheel-diag.log")
	last := int64(-1)
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				n := diagDowns.Load()
				if n == last {
					continue // 没有新按下就不写，避免刷盘
				}
				last = n
				line := fmt.Sprintf("%s 按下%d[物理%d 外部%d 自家%d] 交还%d 注入%dus(峰%d)\n",
					time.Now().Format("15:04:05.000"), n,
					diagDownPhysical.Load(), diagDownExternal.Load(), diagDownSelf.Load(),
					diagReplays.Load(), diagSendUs.Load(), diagSendMaxUs.Load())
				f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
				if err != nil {
					return
				}
				_, _ = f.WriteString(line)
				_ = f.Close()
			}
		}
	}()
	return func() { close(done) }
}

type triggerPoint struct{ x, y int32 }

// triggerGesture 只由安装钩子的那条线程读写（回调与泵同线程），无需加锁。
// 唯一的例外是 time.AfterFunc 的回调：它只做 PostThreadMessage，不碰本结构。
type triggerGesture struct {
	show func(x, y int)
	post func(req uintptr)     // 转交泵线程（测试可替换）
	send func(flags ...uint32) // 注入出口（测试可替换）

	origin     triggerPoint
	t0         time.Time
	timer      *time.Timer
	dx, dy     int32 // 位移容差（物理像素）
	stroke     *wheelStroke
	armed      bool // 右键按下已吞、待判长按/短按
	revealed   bool // 拖拽让位已发生：按下已补回放，后续事件原样放行
	suppressed bool // 阈值已弹窗：本次手势的抬起必须吞净
}

// hook 是回调侧的纯判定：只比较时间与坐标、置标志、投递请求，返回是否吞掉本事件。
func (g *triggerGesture) hook(msg uintptr, p triggerPoint, now time.Time) bool {
	switch msg {
	case triggerDown:
		// 轮盘已显示：右键原样放行，不再"吞掉+补发"。补发的那一对要重走一遍
		// 完整输入链才落地，这一圈往返就是机主实测"唤出后再单击右键微卡"的来源。
		// 放行后事件由弹窗的鼠标捕获接住（弹窗自己吞掉右键、不弹上下文菜单）。
		if activeWheel.Load() != nil {
			return false
		}
		diagDowns.Add(1)
		g.origin, g.t0 = p, now
		g.armed, g.revealed, g.suppressed = true, false, false
		if g.stroke != nil {
			g.stroke.cancel()
			g.stroke = nil
		}
		g.startTimer()
		// 吞掉按下：系统的按键状态随"按下"更新，若放行按下而吞掉抬起，
		// 前台应用会永远认为右键还按着（hanxi TROUBLESHOOTING #29）。
		return true
	case triggerMove:
		if g.suppressed {
			g.stroke.input(wheelStrokeMove, p) // 仅供落点交接，光标照常走
			return false
		}
		if !g.armed || g.revealed {
			return false // 没接管任何东西：移动绝不吞、绝不排队
		}
		if abs32(p.x-g.origin.x) > g.dx || abs32(p.y-g.origin.y) > g.dy {
			// 右键拖拽成形：补回按下，之后的移动与抬起原样放行，让应用收尾。
			g.revealed = true
			g.stopTimer()
			g.post(reqRightDown)
		}
		return false
	case triggerUp:
		diagUps.Add(1)
		switch {
		case g.suppressed:
			g.stroke.input(wheelStrokeUp, p)
			diagInjects.Add(0)
			g.endGesture()
			return true // 整次右键归轮盘消费：宿主没有配对消息，不弹菜单
		case g.armed:
			g.armed = false
			g.stopTimer()
			switch {
			case g.revealed:
				return false // 拖拽已交还：让真实抬起原样过去
			case now.Sub(g.t0) >= triggerHold:
				g.startWheel(p) // 阈值判定迟到：抬手才达阈值也按长按处理
				return true
			default:
				g.post(reqRightClick) // 普通短按：交还完整一对右键
				return true
			}
		default:
			return false
		}
	case leftDown, middleDown, xDown:
		// 另一只键按下 = 用户改主意了：作废长按判定。事件本身原样放行。
		g.cancelHold()
		return false
	default:
		// 滚轮、抬起、其它消息：与手势无关，一律原样放行（滚轮不该取消长按）。
		return false
	}
}

// cancelHold 处理长按未定时的另一键按下：视同放弃这次长按，补回那一下右键。
// 阈值后（suppressed）不打断——本手势的抬起仍将吞净，否则原生菜单盖在弹窗上。
func (g *triggerGesture) cancelHold() {
	if !g.armed || g.revealed || g.suppressed {
		return
	}
	g.armed = false
	g.stopTimer()
	g.post(reqRightClick)
}

// request 是泵线程侧的处理：注入与弹窗都发生在这里，绝不进回调。
func (g *triggerGesture) request(req uintptr) {
	switch req {
	case reqRightClick:
		diagReplays.Add(1)
		g.send(mouseEventfRightDown, mouseEventfRightUp) // 单次批量：中间不可插队
	case reqRightDown:
		diagReplays.Add(1)
		g.send(mouseEventfRightDown)
	case reqThreshold:
		if !g.armed || g.revealed || g.suppressed {
			return
		}
		// 静止长按：盘开在按下处。取实时光标会被别的输入源带偏，也让
		// "手抖一点就跑到别处"成为可能。
		g.startWheel(g.origin)
	case reqQuit:
		if g.armed && !g.revealed && !g.suppressed {
			g.armed = false
			g.stopTimer()
			g.send(mouseEventfRightDown, mouseEventfRightUp) // 别把宿主留在按住态
		}
		g.endGesture()
	}
}

// startWheel 唤出轮盘：标记 suppressed（抬手吞净），并把落点交给弹窗线程。
func (g *triggerGesture) startWheel(p triggerPoint) {
	g.armed, g.suppressed = false, true
	g.stopTimer()
	diagFires.Add(1)
	s := &wheelStroke{last: p, msg: wheelStrokeMove}
	if !currentStroke.CompareAndSwap(nil, s) {
		// 已有一个弹窗占着手势：这一下按短按交还，配对完整。
		g.suppressed = false
		diagReplays.Add(1)
		g.send(mouseEventfRightDown, mouseEventfRightUp)
		return
	}
	g.stroke = s
	go func(p triggerPoint) {
		defer s.finish()
		g.show(int(p.x), int(p.y))
	}(p)
}

// startTimer 复位阈值定时器。刻意用 time.AfterFunc 而非内核线程定时器：
// 后者到期经用户 APC 执行回调，真机实测会直接把进程打崩（hanxi #29）。
// 到期回调只做一件事——向泵线程投递 reqThreshold，判定与注入全在泵线程。
func (g *triggerGesture) startTimer() {
	fire := func() { g.post(reqThreshold) }
	if g.timer == nil {
		g.timer = time.AfterFunc(triggerHold, fire)
		return
	}
	g.timer.Reset(triggerHold)
}

func (g *triggerGesture) stopTimer() {
	if g.timer != nil {
		g.timer.Stop()
	}
}

// endGesture 终结当前待判手势：停表并复位标志（各终止路径共用）。
func (g *triggerGesture) endGesture() {
	g.stopTimer()
	g.armed, g.revealed, g.suppressed = false, false, false
	if g.stroke != nil {
		g.stroke = nil
	}
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// injector 把真正的 SendInput 从"装钩子的那条线程"上摘下来，交给独立 worker。
// 低级钩子回调由系统派发回装钩线程；若该线程正卡在 SendInput 里，回调无法
// 执行，系统要等满 LowLevelHooksTimeout（实测 ~310ms）才放行，期间物理移动
// 全排队 = 光标冻一下。泵线程只 submit 请求后立刻回到 GetMessage，注入在别的
// goroutine 上完成。单个 worker + FIFO 保证一对 DOWN+UP 顺序、不与其他交还交错。
type injector struct {
	inject func(flags ...uint32)
	q      chan []uint32
	done   chan struct{}
}

func newInjector(inject func(flags ...uint32)) *injector {
	in := &injector{inject: inject, q: make(chan []uint32, 32), done: make(chan struct{})}
	go func() {
		defer close(in.done)
		for flags := range in.q {
			in.inject(flags...)
		}
	}()
	return in
}

// submit 非阻塞入队；worker 万一堵死（32 深积压），宁可让泵线程内联注入这一
// 批（至少把键交还、不留按住态），也绝不丢弃一次交还。
func (in *injector) submit(flags ...uint32) {
	select {
	case in.q <- flags:
	default:
		in.inject(flags...)
	}
}

// close 在摘钩之后调用：排空已入队的交还（尤其关停时那一下按下），再收 worker。
func (in *injector) close() {
	close(in.q)
	<-in.done
}

// injectRight 在注入线程上执行一次右键批量注入（不带坐标 = 当前光标处；
// dwExtraInfo 盖自家暗号，回调据此放行，绝不二次进入长按判定）。
func injectRight(flags ...uint32) {
	if len(flags) == 0 {
		return
	}
	inputs := make([]nativeMouseInput, len(flags))
	for i, f := range flags {
		inputs[i].flags = f
		inputs[i].extra = injectTag
	}
	begin := time.Now() // 注入耗时：SendInput 走完整输入链到前台窗口的往返
	r, _, _ := triggerSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
	recordSend(begin)
	if r != uintptr(len(flags)) {
		injectFail.Add(1)
	} else {
		diagInjects.Add(int64(len(flags)))
	}
}

// nativeMouseInput 对应 x64 INPUT（仅取 MOUSEINPUT 联合成员）。
type nativeMouseInput struct {
	typ, pad                        uint32
	x, y                            int32
	data, flags, timestamp, padding uint32
	extra                           uintptr
}

// injectTag 写进自家注入事件的 dwExtraInfo。钩子只跳"自己人"——本机输入栈
// （驱动/改造软件）送的事件也可能带 LLMHF_INJECTED，一律跳过会把长按整个废掉。
const injectTag = 0x475857484C

type triggerMouseData struct {
	point       triggerPoint
	data, flags uint32
	ts          uint32
	extra       uintptr
}

type triggerMessage struct {
	window         uintptr
	message        uint32
	wParam, lParam uintptr
	timestamp      uint32
	point          triggerPoint
	private        uint32
}

func triggerHook(code int32, msg, param uintptr) uintptr {
	if code >= 0 {
		if g := triggerActive.Load(); g != nil {
			m := *(**triggerMouseData)(unsafe.Pointer(&param))
			// 接管判据用 OS 强制的 LLMHF_*INJECTED 标志，而非自家 tag：任何注入
			// 事件（自家或别的软件回放）都不再当物理手势吞掉——否则与对方钩子
			// 形成跨进程反馈环（实测每秒数千次按下，淹没长按、刷掉托盘右键菜单）。
			const injectedMask = 0x01 | 0x02 // LLMHF_INJECTED | LLMHF_LOWER_IL_INJECTED
			injected := m.flags&injectedMask != 0
			if msg == triggerDown {
				switch {
				case m.extra == injectTag:
					diagDownSelf.Add(1)
				case injected:
					diagDownExternal.Add(1)
				default:
					diagDownPhysical.Add(1)
				}
			}
			if !injected && g.hook(msg, m.point, time.Now()) {
				return 1
			}
			// 轮盘已显示时，盘外左键按下：收起弹窗，但这一次点击仍交还宿主。
			if !injected && msg == leftDown {
				if target := activeWheel.Load(); target != nil {
					x, y := int64(m.point.x-target.x), int64(m.point.y-target.y)
					r := int64(target.size) / 2
					if (x-r)*(x-r)+(y-r)*(y-r) >= r*r {
						postWheelMouse.Call(target.hwnd, 0x0010, 0, 0) // dismiss without consuming the click
					}
				}
			}
		}
	}
	r, _, _ := triggerNext.Call(0, uintptr(code), msg, param)
	return r
}

// Start installs a process-wide right-hold listener. show runs outside the
// hook thread and receives physical screen coordinates (which can be negative).
func Start(show func(x, y int)) (func(), error) {
	return startTrigger(show, injectRight, func(*triggerGesture) (func(), error) { return installSystemHook() })
}

// installSystemHook 在泵线程上装 WH_MOUSE_LL；低级钩子回调必须跑在安装它的
// 线程上，且该线程要泵消息，所以装钩子与消息循环同线程。
func installSystemHook() (func(), error) {
	module, _, _ := triggerModule.Call(0)
	hook, _, e := triggerInstall.Call(14, triggerProc, module, 0)
	if hook == 0 {
		return nil, fmt.Errorf("quickwheel: SetWindowsHookExW: %w", e)
	}
	return func() { triggerRemove.Call(hook) }, nil
}

func startTrigger(show func(x, y int), send func(flags ...uint32), install func(*triggerGesture) (func(), error)) (func(), error) {
	if show == nil {
		return nil, errors.New("quickwheel: missing show callback")
	}
	var tid atomic.Uint32
	ready, done := make(chan error, 1), make(chan struct{})
	var g *triggerGesture
	go func() {
		defer close(done)
		// 低级钩子回调要求在安装线程上泵消息，必须锁线程。
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		dx, _, _ := triggerMetric.Call(68) // SM_CXDRAG / SM_CYDRAG
		dy, _, _ := triggerMetric.Call(69)
		in := newInjector(send) // 注入挪出钩子线程，泵线程绝不在 SendInput 里等回调
		defer in.close()        // 注册在 remove 之前：摘钩后才排空交还队列
		g = &triggerGesture{
			show: show,
			send: in.submit,
			dx:   max(int32(triggerMaxMove), int32(dx)),
			dy:   max(int32(triggerMaxMove), int32(dy)),
		}
		g.post = func(req uintptr) {
			if req == reqRightClick || req == reqRightDown {
				diagPostAt.Store(time.Now().UnixNano()) // 交还请求：量回调→泵的唤醒延迟
			}
			if t := tid.Load(); t != 0 {
				triggerPost.Call(uintptr(t), wmApp, req, 0)
			}
		}
		if !triggerActive.CompareAndSwap(nil, g) {
			ready <- errors.New("quickwheel: listener already running")
			return
		}
		defer triggerActive.Store(nil)
		defer g.endGesture()
		remove, err := install(g)
		if err != nil {
			ready <- err
			return
		}
		defer remove()
		tid.Store(windows.GetCurrentThreadId())
		diagLoopExit.Store(0)
		diagLoop.Store(1)
		defer diagLoop.Store(0)
		stopDiag := startDiagDump() // 临时：把交还往返延迟落盘，供离线判读
		defer stopDiag()
		ready <- nil

		var m triggerMessage
		for {
			r, _, _ := triggerGet.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(uint32(r)) <= 0 {
				if int32(r) < 0 {
					diagLoopExit.Store(-1)
				} else {
					diagLoopExit.Store(1)
				}
				return
			}
			// 线程消息（window=0）的 WM_APP：注入与阈值判定都在这里，回调里
			// 一次都不做——否则重入输入链直接死锁。
			if m.window == 0 && m.message == wmApp {
				recordWake() // 取出交还请求：此刻算"回调投递→泵唤醒"的延迟
				g.request(m.wParam)
				if m.wParam == reqQuit {
					return // 已把手上的按键交还，再退出循环
				}
				continue
			}
			triggerTranslate.Call(uintptr(unsafe.Pointer(&m)))
			triggerDispatch.Call(uintptr(unsafe.Pointer(&m)))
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
		// 只投 reqQuit：泵线程收尾时自己退出循环。刻意不再投 WM_QUIT——循环会在
		// reqQuit 处先返回，那条 WM_QUIT 就滞留在该 OS 线程的队列里；线程被 Go
		// 复用后，下一个监听器刚进 GetMessage 就被它打死（表现为"钩子装了但
		// 完全不响应"）。等待有界：卡在原生调用里时如实报告，不把退出吊死。
		if t := tid.Load(); t != 0 {
			triggerPost.Call(uintptr(t), wmApp, reqQuit, 0)
		}
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			diagLoopExit.Store(-2)
			fmt.Fprintln(os.Stderr, "guixu: 轮盘钩子线程未在 3s 内退出")
		}
	}), nil
}
