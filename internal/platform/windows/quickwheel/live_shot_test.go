package quickwheel

import (
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"guixu/internal/platform/windows/msgwin"
)

func TestLiveWheelShots(t *testing.T) {
	if os.Getenv("GUIXU_LIVE_SHOT") == "" {
		t.Skip("set GUIXU_LIVE_SHOT=1 to drive the real wheel on the desktop")
	}
	// 与生产一致：采集线程与弹窗线程都要 DPI 感知（goroutine 会漂线程，
	// 各自 LockOSThread+设置）。任一边 unaware 都会坐标系错位出假黑环。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dpi := popUser.NewProc("SetThreadDpiAwarenessContext")
	if dpi.Find() != nil {
		old, _, _ := dpi.Call(^uintptr(3))
		defer dpi.Call(old)
	}
	items := sixWheelItems()
	items[2].Children = []Item{
		{Label: "上传", Feature: "flclash"},
		{Label: "下载", Feature: "mangodisk"},
		{Label: "端口", Feature: "portscan"},
		{Label: "日志", Feature: "logread"},
	}
	cx, cy := 1400, 420 // 屏幕可见位：轮盘中心（避开左上角窗口，机主可目视）
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		dpi := popUser.NewProc("SetThreadDpiAwarenessContext")
		if dpi.Find() != nil {
			old, _, _ := dpi.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2
			defer dpi.Call(old)
		}
		done <- ShowStyled(cx, cy, items, false) // ShowStyled 收的是中心坐标
	}()
	h := msgwin.WaitForClass("Guixu.QuickWheel.Popup", uint32(os.Getpid()), 3*time.Second)
	if h == 0 {
		t.Fatal("popup not found")
	}
	defer msgwin.Post(h, 0x10, 0)
	time.Sleep(200 * time.Millisecond)
	popUser.NewProc("SendMessageW").Call(h, 0x000f, 0, 0) // 强制首帧 ULW 推上去
	time.Sleep(200 * time.Millisecond)

	out := filepath.FromSlash("../../../../artifacts/speedtest")
	shot := func(name string) {
		var bounds popRect
		if ok, _, _ := popUser.NewProc("GetWindowRect").Call(h, uintptr(unsafe.Pointer(&bounds))); ok == 0 {
			t.Fatal("GetWindowRect")
		}
		vis, _, _ := popUser.NewProc("IsWindowVisible").Call(h)
		t.Logf("SHOT %s bounds=(%d,%d,%d,%d) visible=%d ulwFail=%d", name, bounds.left, bounds.top, bounds.right, bounds.bottom, vis, ulwFailures.Load())
		w, hh := int(bounds.right-bounds.left), int(bounds.bottom-bounds.top)
		screen, _, _ := popUser.NewProc("GetDC").Call(0)
		mem, _, _ := popGDI.NewProc("CreateCompatibleDC").Call(screen)
		info := bitmapInfo(w)
		var bits *uint32
		bmp, _, _ := popGDI.NewProc("CreateDIBSection").Call(mem, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
		popGDI.NewProc("SelectObject").Call(mem, bmp)
		// 抓真实屏幕合成结果（用户所见）：SRCCOPY|CAPTUREBLT——
		// 缺 CAPTUREBLT(0x40000000) 位会跳过 layered 窗口；
		// PrintWindow 则把 alpha=0 拍平到黑底，是采集假象不是屏幕。
		if _, _, e := popGDI.NewProc("BitBlt").Call(mem, 0, 0, uintptr(w), uintptr(hh), screen, uintptr(int(bounds.left)), uintptr(int(bounds.top)), 0x40CC0020); e != nil && e != syscall.Errno(0) {
			t.Fatalf("BitBlt: %v", e)
		}
		popGDI.NewProc("GdiFlush").Call()
		n2w := func() int { return w / 2 }
		pix := unsafe.Slice(bits, w*hh)
		// 哨兵：盘外不得是床底色（0x00010203 违反预乘约定，会被 DWM
		// 某些通路画成不透明黑弧——机主 2026-12-14 实测回归钉）。
		if v := pix[(n2w()-int(float64(w)*200/512))*w+n2w()]; v&0xffffff == 0x010203 {
			t.Errorf("%s: 盘外出现床底色残留（黑弧之源）", name)
		}
		img := make([]byte, w*hh*4)
		for i, v := range pix {
			img[i*4] = byte(v >> 16)
			img[i*4+1] = byte(v >> 8)
			img[i*4+2] = byte(v)
			img[i*4+3] = 255
		}
		writeLivePNG(t, filepath.Join(out, name), img, w, hh)
		popGDI.NewProc("DeleteObject").Call(bmp)
		popGDI.NewProc("DeleteDC").Call(mem)
		popUser.NewProc("ReleaseDC").Call(0, screen)
		t.Log("shot:", name)
	}
	move := func(a, r float64) {
		x := int(math.Round(r * math.Sin(a)))
		y := int(math.Round(-r * math.Cos(a)))
		lp := uintptr(uint16(x+256)) | uintptr(uint16(y+256))<<16
		syscall.NewLazyDLL("user32.dll").NewProc("PostMessageW").Call(h, 0x0200, 0, lp)
	}
	// 悬停也要经 stroke-move 通道：生产里指针由 stroke 会话驱动，
	// 裸 WM_MOUSEMOVE 在无钩子环境可能不进 move()。
	// （与 move 同参，双投保证状态机吃到。）
	moveDual := func(a, r float64) {
		move(a, r)
		syscall.NewLazyDLL("user32.dll").NewProc("PostMessageW").Call(h, wheelStrokeMove, 0, uintptr(uint16(int(math.Round(r*math.Sin(a)))+256))|uintptr(uint16(int(math.Round(-r*math.Cos(a)))+256))<<16)
	}
	step := 2 * math.Pi / float64(len(items))
	mid := (2 + 0.5) * step // 「传输」= 分组瓣

	shot("R-wheel-live-idle.png")
	moveDual(mid, 120) // 悬停分组瓣
	time.Sleep(400 * time.Millisecond)
	shot("R-wheel-live-hover.png")
	moveDual(mid, 167) // 跨入冷隙：分组必须不收
	time.Sleep(400 * time.Millisecond)
	shot("R-wheel-live-gap.png")
	moveDual(mid, 210) // 进入子环
	time.Sleep(300 * time.Millisecond)
	shot("R-wheel-live-child.png")
	msgwin.Post(h, 0x10, 0)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("window did not close")
	}
}

func writeLivePNG(t *testing.T, path string, rgba []byte, w, h int) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	copy(img.Pix, rgba)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
