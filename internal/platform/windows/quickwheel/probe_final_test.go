package quickwheel

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"guixu/internal/platform/windows/msgwin"
)

func TestProbeFinal(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dpi := popUser.NewProc("SetThreadDpiAwarenessContext")
	if dpi.Find() != nil {
		old, _, _ := dpi.Call(^uintptr(3))
		defer dpi.Call(old)
	}
	capture := func(name string) {
		sw, _, _ := popUser.NewProc("GetSystemMetrics").Call(78)
		sh, _, _ := popUser.NewProc("GetSystemMetrics").Call(79)
		x0, y0 := int(sw)/2-256, int(sh)/2-256
		screen, _, _ := popUser.NewProc("GetDC").Call(0)
		mem, _, _ := popGDI.NewProc("CreateCompatibleDC").Call(screen)
		info := bitmapInfo(512)
		var bits *uint32
		bmp, _, _ := popGDI.NewProc("CreateDIBSection").Call(mem, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
		popGDI.NewProc("SelectObject").Call(mem, bmp)
		popGDI.NewProc("BitBlt").Call(mem, 0, 0, 512, 512, screen, uintptr(x0), uintptr(y0), 0x40CC0020)
		popGDI.NewProc("GdiFlush").Call()
		pix := unsafe.Slice(bits, 512*512)
		img := image.NewNRGBA(image.Rect(0, 0, 512, 512))
		for i, v := range pix {
			img.Pix[i*4] = byte(v >> 16)
			img.Pix[i*4+1] = byte(v >> 8)
			img.Pix[i*4+2] = byte(v)
			img.Pix[i*4+3] = 255
		}
		f, _ := os.Create(filepath.Join("..", "..", "..", "..", "artifacts", "speedtest", name))
		png.Encode(f, img)
		f.Close()
		popGDI.NewProc("DeleteObject").Call(bmp)
		popGDI.NewProc("DeleteDC").Call(mem)
		popUser.NewProc("ReleaseDC").Call(0, screen)
	}
	capture("T-baseline.png")
	done := make(chan error, 1)
	items := sixWheelItems()
	items[2].Children = []Item{{Label: "上传"}, {Label: "下载"}, {Label: "端口"}, {Label: "日志"}}
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		d2 := popUser.NewProc("SetThreadDpiAwarenessContext")
		if d2.Find() != nil {
			old, _, _ := d2.Call(^uintptr(3))
			defer d2.Call(old)
		}
		sw, _, _ := popUser.NewProc("GetSystemMetrics").Call(78)
		sh, _, _ := popUser.NewProc("GetSystemMetrics").Call(79)
		done <- ShowStyled(int(sw)/2, int(sh)/2, items, false)
	}()
	h := msgwin.WaitForClass("Guixu.QuickWheel.Popup", uint32(os.Getpid()), 3*time.Second)
	if h == 0 {
		t.Fatal("no popup")
	}
	time.Sleep(300 * time.Millisecond)
	popUser.NewProc("SendMessageW").Call(h, 0x000f, 0, 0)
	time.Sleep(250 * time.Millisecond)
	capture("T-wheel.png")
	msgwin.Post(h, 0x10, 0)
	<-done
	time.Sleep(300 * time.Millisecond)
	capture("T-after.png")
}
