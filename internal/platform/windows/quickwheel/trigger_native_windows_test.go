package quickwheel

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

const fixtureMouseMessage = 0x8000 + 101

// Feed the production loop on its owning native thread. The fixture uses a
// message-only window so real user movement cannot cancel a stationary hold.
type nativeTriggerFixture struct {
	g      *triggerGesture
	h      uintptr
	ack    chan bool
	events chan replayEvent
	states chan bool
}

var nativeFixtures sync.Map
var fixtureClass, _ = syscall.UTF16PtrFromString("Guixu.Test.Trigger")
var fixtureProc = syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
	if m == fixtureMouseMessage {
		if state, ok := nativeFixtures.Load(h); ok {
			f := state.(*nativeTriggerFixture)
			consumed := f.g.handle(replayEvent{msg: w, point: triggerPoint{int32(int16(l)), int32(int16(l >> 16))}}, time.Now())
			f.g.updateTimer()
			f.ack <- consumed
		}
		return 0
	}
	if m == fixtureMouseMessage+1 {
		if state, ok := nativeFixtures.Load(h); ok {
			f := state.(*nativeTriggerFixture)
			f.states <- f.g.stopping
		}
		return 0
	}
	r, _, _ := popUser.NewProc("DefWindowProcW").Call(h, m, w, l)
	return r
})
var registerFixture = sync.OnceValue(func() error {
	instance, _, _ := triggerModule.Call(0)
	wc := popClassSpec{proc: fixtureProc, instance: instance, name: fixtureClass}
	if r, _, err := popUser.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return err
	}
	return nil
})

func newNativeFixture() *nativeTriggerFixture {
	return &nativeTriggerFixture{ack: make(chan bool, 8), events: make(chan replayEvent, 32), states: make(chan bool, 8)}
}

func (f *nativeTriggerFixture) install(g *triggerGesture) (func(), error) {
	if err := registerFixture(); err != nil {
		return nil, err
	}
	instance, _, _ := triggerModule.Call(0)
	h, _, err := popUser.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(fixtureClass)), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, instance, 0)
	if h == 0 {
		return nil, err
	}
	f.g, f.h = g, h
	nativeFixtures.Store(h, f)
	return func() {
		popUser.NewProc("DestroyWindow").Call(h)
		nativeFixtures.Delete(h)
	}, nil
}

func (f *nativeTriggerFixture) inject(e replayEvent) bool { f.events <- e; return true }

func (f *nativeTriggerFixture) send(t *testing.T, msg uintptr, p triggerPoint) bool {
	t.Helper()
	if ok, _, _ := popUser.NewProc("PostMessageW").Call(f.h, fixtureMouseMessage, msg, uintptr(uint16(int16(p.x)))|uintptr(uint16(int16(p.y)))<<16); ok == 0 {
		t.Fatal("could not post native fixture input")
	}
	select {
	case consumed := <-f.ack:
		return consumed
	case <-time.After(time.Second):
		t.Fatalf("native loop did not process input: %s", Diag())
		return false
	}
}

func (f *nativeTriggerFixture) right(t *testing.T, down bool) {
	t.Helper()
	msg := uintptr(triggerUp)
	if down {
		msg = triggerDown
	}
	if !f.send(t, msg, triggerPoint{400, 400}) {
		t.Fatal("right press/release was not taken over")
	}
}

func (f *nativeTriggerFixture) move(t *testing.T, p triggerPoint) {
	t.Helper()
	if f.send(t, triggerMove, p) {
		t.Fatal("a physical move was swallowed by the hook")
	}
}

func (f *nativeTriggerFixture) stopping(t *testing.T) bool {
	t.Helper()
	if ok, _, _ := popUser.NewProc("PostMessageW").Call(f.h, fixtureMouseMessage+1, 0, 0); ok == 0 {
		t.Fatal("native fixture closed before replay drained")
	}
	select {
	case stopped := <-f.states:
		return stopped
	case <-time.After(time.Second):
		t.Fatal("native stop stopped pumping messages")
		return false
	}
}

func TestTriggerNativeStationaryHold(t *testing.T) {
	shown := make(chan error, 2)
	fixture := newNativeFixture()
	stop, err := startTrigger(func(x, y int) { shown <- Show(x, y, []Item{{Label: "应用"}, {Label: "设置"}}) }, fixture.install, fixture.inject)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	t.Cleanup(ClosePopup)
	for cycle := range 2 {
		fixture.right(t, true)
		deadline := time.Now().Add(triggerHold + time.Second)
		var target *wheelTarget
		for target == nil && time.Now().Before(deadline) {
			target = activeWheel.Load()
			if target == nil {
				time.Sleep(5 * time.Millisecond)
			}
		}
		fixture.right(t, false)
		if target == nil {
			t.Fatalf("hold %d did not display a wheel: %s", cycle+1, Diag())
		}
		if visible, _, _ := triggerUser32.NewProc("IsWindowVisible").Call(target.hwnd); visible == 0 {
			t.Fatal("hold created an invisible wheel")
		}
		if activeWheel.Load() != target {
			t.Fatal("right release dismissed the wheel")
		}
		if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" && cycle == 0 {
			// Wait for the native paint and compositor, not just HWND visibility.
			popUser.NewProc("UpdateWindow").Call(target.hwnd)
			syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmFlush").Call()
			captureNativeWheel(t, target, filepath.Join(dir, "quickwheel-native.png"))
		}
		ClosePopup()
		select {
		case err := <-shown:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(time.Second):
			t.Fatal("wheel callback did not finish after native cleanup")
		}
	}
}

// Capture the actual desktop region, including native composition and clipping.
func captureNativeWheel(t *testing.T, target *wheelTarget, path string) {
	t.Helper()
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

func TestTriggerNativeShortClickReplay(t *testing.T) {
	fixture := newNativeFixture()
	unexpected := make(chan struct{}, 1)
	stop, err := startTrigger(func(int, int) { unexpected <- struct{}{} }, fixture.install, fixture.inject)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	fixture.right(t, true)
	fixture.right(t, false)
	for _, want := range []uintptr{triggerDown, triggerUp} {
		select {
		case got := <-fixture.events:
			if got.msg != want {
				t.Fatalf("replayed mouse message %#x, want %#x", got.msg, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing replay %#x: %s", want, Diag())
		}
	}
	select {
	case <-unexpected:
		t.Fatal("short click opened a wheel")
	case <-time.After(triggerHold + 50*time.Millisecond):
	}
}
