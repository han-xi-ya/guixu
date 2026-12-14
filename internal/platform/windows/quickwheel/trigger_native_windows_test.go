package quickwheel

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// 实机档（零系统输入面）：复用**同一条生产泵线程**——真实 LockOSThread、真实
// GetMessage 循环、真实 time.AfterFunc→PostThreadMessage 阈值投递、真实弹窗与
// 真实 SendInput 出口（出口换成记录器）。唯一被替换的是"装全局钩子"这一步：
// 改成一个只在本线程收消息的 message-only 窗口，事件由测试投递。
//
// 刻意不装 WH_MOUSE_LL、不注入任何事件：本机已实测到 SendInput 在钩子链里
// 可能不返回，且这样的进程退出后会留下杀不掉的单线程僵尸（任务卡 §六）。
// 物理鼠标手势属机主人工验收，不在 go test 里做。
const fixtureInput = wmApp + 1

type nativeFixture struct {
	g        *triggerGesture
	hwnd     uintptr
	verdicts chan bool
	sent     chan []uint32
}

var (
	fixtures        sync.Map // hwnd -> *nativeFixture
	fixtureClass, _ = syscall.UTF16PtrFromString("Guixu.Test.Trigger")
	fixtureOnce     sync.Once
	fixtureProc     = syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
		v, ok := fixtures.Load(h)
		if m == fixtureInput && ok {
			f := v.(*nativeFixture)
			pt := triggerPoint{int32(int16(uint16(l))), int32(int16(uint16(l >> 16)))}
			f.verdicts <- f.g.hook(w, pt, time.Now())
			return 0
		}
		r, _, _ := popUser.NewProc("DefWindowProcW").Call(h, m, w, l)
		return r
	})
)

func (f *nativeFixture) install(g *triggerGesture) (func(), error) {
	var regErr error
	fixtureOnce.Do(func() {
		module, _, _ := triggerModule.Call(0)
		wc := popClassSpec{proc: fixtureProc, instance: module, name: fixtureClass}
		if r, _, err := popUser.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			regErr = err
		}
	})
	if regErr != nil {
		return nil, regErr
	}
	module, _, _ := triggerModule.Call(0)
	h, _, err := popUser.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(fixtureClass)), 0,
		0, 0, 0, 0, 0, ^uintptr(2), 0, module, 0) // HWND_MESSAGE
	if h == 0 {
		return nil, err
	}
	f.g, f.hwnd = g, h
	fixtures.Store(h, f)
	return func() {
		popUser.NewProc("DestroyWindow").Call(h)
		fixtures.Delete(h)
	}, nil
}

func (f *nativeFixture) send(flags ...uint32) { f.sent <- flags }

func newNativeFixture() *nativeFixture {
	return &nativeFixture{verdicts: make(chan bool, 16), sent: make(chan []uint32, 16)}
}

// input 把一次鼠标事件投到泵线程（窗口过程与消息泵同线程，天然串行），
// 返回钩子的吞放判定。
func (f *nativeFixture) input(t *testing.T, msg uintptr, pt triggerPoint) bool {
	t.Helper()
	if ok, _, _ := popUser.NewProc("PostMessageW").Call(f.hwnd, fixtureInput, msg,
		uintptr(uint16(int16(pt.x)))|uintptr(uint16(int16(pt.y)))<<16); ok == 0 {
		t.Fatal("native pump thread is not processing messages")
	}
	select {
	case consumed := <-f.verdicts:
		return consumed
	case <-time.After(2 * time.Second):
		t.Fatalf("pump thread did not handle the event: %s", Diag())
		return false
	}
}

// nextSent 取泵线程交还宿主的一批注入（一次批量 = DOWN+UP 成对）。
func (f *nativeFixture) nextSent(t *testing.T, timeout time.Duration) []uint32 {
	t.Helper()
	select {
	case flags := <-f.sent:
		return flags
	case <-time.After(timeout):
		return nil
	}
}

func TestNativePumpLongPressOpensWheel(t *testing.T) {
	shown := make(chan struct{}, 2)
	f := newNativeFixture()
	stop, err := startTrigger(func(int, int) { shown <- struct{}{} }, f.send, f.install)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	at := triggerPoint{600, 400}
	if !f.input(t, triggerDown, at) {
		t.Fatal("right press must be taken over")
	}
	if f.input(t, triggerMove, triggerPoint{602, 401}) {
		t.Fatal("a jitter move must reach the host")
	}
	// 真实阈值定时器：静止按住也必须按时唤出（这正是机主报的"唤不出"）。
	select {
	case <-shown:
	case <-time.After(triggerHold + 2*time.Second):
		t.Fatalf("stationary hold did not fire: %s", Diag())
	}
	if !f.input(t, triggerUp, at) {
		t.Fatal("release of a fired hold must be consumed")
	}
	if flags := f.nextSent(t, 300*time.Millisecond); flags != nil {
		t.Fatalf("a fired hold leaked a replay to the host: %+v", flags)
	}
}

func TestNativePumpShortClickReplaysPair(t *testing.T) {
	f := newNativeFixture()
	shown := make(chan struct{}, 1)
	stop, err := startTrigger(func(int, int) { shown <- struct{}{} }, f.send, f.install)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	at := triggerPoint{600, 400}
	f.input(t, triggerDown, at)
	if !f.input(t, triggerUp, at) {
		t.Fatal("taken-over release must be consumed")
	}
	flags := f.nextSent(t, 2*time.Second)
	if len(flags) != 2 || flags[0] != mouseEventfRightDown || flags[1] != mouseEventfRightUp {
		t.Fatalf("short click must replay one complete pair, got %+v", flags)
	}
	select {
	case <-shown:
		t.Fatal("a short click opened a wheel")
	case <-time.After(triggerHold + 300*time.Millisecond):
	}
}

// 关停必须先把手上的按下交还宿主，再退出消息循环（否则应用停在按住态）。
func TestNativePumpQuitHandsBackHeldPress(t *testing.T) {
	f := newNativeFixture()
	stop, err := startTrigger(func(int, int) {}, f.send, f.install)
	if err != nil {
		t.Fatal(err)
	}
	f.input(t, triggerDown, triggerPoint{600, 400})
	stopped := make(chan struct{})
	go func() {
		stop()
		close(stopped)
	}()
	flags := f.nextSent(t, 2*time.Second)
	if len(flags) != 2 || flags[0] != mouseEventfRightDown || flags[1] != mouseEventfRightUp {
		t.Fatalf("stop must hand back the held press, got %+v", flags)
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatalf("stop did not finish: %s", Diag())
	}
}

// 重复 Start 必须被拒（全进程一个钩子），且 stop 可重复调用。
func TestNativePumpSingleInstance(t *testing.T) {
	f := newNativeFixture()
	stop, err := startTrigger(func(int, int) {}, f.send, f.install)
	if err != nil {
		t.Fatal(err)
	}
	if dup, err := startTrigger(func(int, int) {}, f.send, f.install); err == nil {
		dup()
		t.Fatal("duplicate listener accepted")
	}
	stop()
	stop()
}

// captureNativeWheel 抓真实桌面区域（含 DWM 合成与色键裁剪），不是离屏缓冲。
func captureNativeWheel(t *testing.T, target *wheelTarget, path string) {
	t.Helper()
	popUser.NewProc("UpdateWindow").Call(target.hwnd)
	syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmFlush").Call()
	dc, _, _ := popUser.NewProc("GetDC").Call(0)
	defer popUser.NewProc("ReleaseDC").Call(0, dc)
	mem, _, _ := popGDI.NewProc("CreateCompatibleDC").Call(dc)
	defer popGDI.NewProc("DeleteDC").Call(mem)
	info := bitmapInfo(int(target.size))
	var bits *byte
	bmp, _, _ := popGDI.NewProc("CreateDIBSection").Call(mem, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 {
		t.Fatal("native screenshot DIB creation failed")
	}
	defer popGDI.NewProc("DeleteObject").Call(bmp)
	old, _, _ := popGDI.NewProc("SelectObject").Call(mem, bmp)
	defer popGDI.NewProc("SelectObject").Call(mem, old)
	if ok, _, _ := popGDI.NewProc("BitBlt").Call(mem, 0, 0, uintptr(target.size), uintptr(target.size), dc, uintptr(target.x), uintptr(target.y), 0x40cc0020); ok == 0 {
		t.Fatal("native screenshot capture failed")
	}
	popGDI.NewProc("GdiFlush").Call()
	im := image.NewRGBA(image.Rect(0, 0, int(target.size), int(target.size)))
	pix := unsafe.Slice(bits, len(im.Pix))
	for i := 0; i < len(pix); i += 4 {
		im.Pix[i], im.Pix[i+1], im.Pix[i+2], im.Pix[i+3] = pix[i+2], pix[i+1], pix[i], 255
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, im); err != nil {
		t.Fatal(err)
	}
}

// 真实弹窗：长按唤出后必须可见、完整绘制，且松手不收起。
func TestNativePumpWheelIsVisible(t *testing.T) {
	shown := make(chan error, 1)
	f := newNativeFixture()
	stop, err := startTrigger(func(x, y int) {
		shown <- Show(x, y, []Item{{Label: "应用"}, {Label: "设置"}})
	}, f.send, f.install)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	t.Cleanup(ClosePopup)
	runtime.GC()
	f.input(t, triggerDown, triggerPoint{700, 500})
	deadline := time.Now().Add(triggerHold + 3*time.Second)
	var target *wheelTarget
	for target == nil && time.Now().Before(deadline) {
		if target = activeWheel.Load(); target == nil {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if target == nil {
		t.Fatalf("hold did not display a wheel: %s", Diag())
	}
	f.input(t, triggerUp, triggerPoint{700, 500})
	if visible, _, _ := popUser.NewProc("IsWindowVisible").Call(target.hwnd); visible == 0 {
		t.Fatal("hold created an invisible wheel")
	}
	if activeWheel.Load() != target {
		t.Fatal("right release dismissed the wheel")
	}
	if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
		captureNativeWheel(t, target, filepath.Join(dir, "quickwheel-native.png"))
	}
}
