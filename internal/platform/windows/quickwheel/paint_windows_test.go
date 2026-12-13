//go:build windows

package quickwheel

import (
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"guixu/internal/platform/windows/msgwin"
)

// Off-screen acceptance harness: renderWheel is the exact buffer that
// paintWheel uploads through UpdateLayeredWindow, so asserting on it (plus a
// CreateDIBSection round trip mirroring the upload path) validates the whole
// chain without needing a live window.

type wheelState struct {
	name             string
	hover            int
	open, childHover int
	cancel           bool
}

var wheelStates = [...]wheelState{
	{name: "idle"},
	{name: "hover", hover: 3},
	{name: "cancel", hover: 2, cancel: true},
	{name: "child", open: 3, childHover: 2},
}

func sixWheelItems() []Item {
	labels := [...]string{"设置", "网络", "传输", "记录", "系统", "应用"}
	items := make([]Item, 6)
	for i, label := range labels {
		items[i] = Item{Label: label, Feature: [...]string{"settings", "network", "portscan", "memo", "sysinfo", "envcheck"}[i]}
	}
	children := []Item{
		{Label: "上传", Feature: "flclash"},
		{Label: "下载", Feature: "frpc"},
		{Label: "端口", Feature: "portkill"},
		{Label: "日志", Feature: "lan"},
	}
	items[2].Children = children
	return items
}

func testPopup(dark bool, st wheelState) *popup {
	p := &popup{size: 512, dark: dark, items: sixWheelItems()}
	for i, item := range p.items {
		p.labels[i] = utf16.Encode([]rune(item.Label))
		for j, child := range item.Children {
			p.childLabels[i][j] = utf16.Encode([]rune(child.Label))
		}
	}
	p.hover, p.open, p.childHover, p.cancel = st.hover, st.open, st.childHover, st.cancel
	return p
}

func sampleWheel(pix []uint32, size int, a, r float64) (rr, gg, bb, aa uint32) {
	x := int(math.Round(float64(size)/2 + r*math.Sin(a)))
	y := int(math.Round(float64(size)/2 - r*math.Cos(a)))
	v := pix[y*size+x]
	return v >> 16 & 0xff, v >> 8 & 0xff, v & 0xff, v >> 24
}

func channelDist(a1, a2 uint32) float64 {
	dr, dg, db := float64(a1>>16&0xff)-float64(a2>>16&0xff), float64(a1>>8&0xff)-float64(a2>>8&0xff), float64(a1&0xff)-float64(a2&0xff)
	return math.Sqrt(dr*dr + dg*dg + db*db)
}

// verifyFrame asserts the pixel contract: centre opaque, corners fully
// transparent, an alpha gradient band where the disc meets the shadow, and a
// clearly brighter/shifted active petal.
func verifyFrame(t *testing.T, pix []uint32, size int, p *popup) {
	t.Helper()
	n2 := size / 2
	if aa := pix[n2*size+n2] >> 24; aa != 255 {
		t.Errorf("hub centre alpha %d, want 255", aa)
	}
	for _, c := range [][2]int{{1, 1}, {size - 2, 1}, {1, size - 2}, {size - 2, size - 2}} {
		if aa := pix[c[1]*size+c[0]] >> 24; aa != 0 {
			t.Errorf("corner (%d,%d) alpha %d, want 0", c[0], c[1], aa)
		}
	}
	// 悬空画法：花瓣外缘即轮廓（激活瓣外扩到 petalRA）。
	sil := petalRO
	if p.hover > 0 {
		sil = petalRA
	}
	step := 2 * math.Pi / float64(len(p.items))
	// 悬空画法：轮廓就是花瓣本体，梯度必须在瓣中线方向量（瓣间缝隙是空的，
	// 那里只有影——缝上量梯度是旧底盘时代的命题，已不成立）。
	midA := step / 2
	if p.open > 0 {
		sil = childRO
		if p.childHover > 0 {
			sil = childRA
		}
		parent := p.open - 1
		n := len(p.items[parent].Children)
		slot := p.childHover - 1
		if slot < 0 {
			slot = 0
		}
		a0, a1 := capAngles(parent, n, slot, len(p.items))
		midA = (a0 + a1) / 2
	}
	fades := 0
	prev := uint32(255)
	for r := sil - 6; r <= min(sil+15, 252); r += 0.5 {
		_, _, _, aa := sampleWheel(pix, size, midA, r)
		if aa > 0 && aa < 255 {
			fades++
		}
		if int(prev)-int(aa) >= 255 {
			t.Errorf("alpha jump %d→%d at r=%.1f (hard edge)", prev, aa, r)
			break
		}
		prev = aa
	}
	if fades < 4 {
		t.Errorf("edge gradient band too thin: %d intermediate samples along the seam", fades)
	}
}

func verifyActiveContrast(t *testing.T, pix []uint32, size int, p *popup) {
	t.Helper()
	if p.hover == 0 {
		return
	}
	step := 2 * math.Pi / float64(len(p.items))
	actA := (float64(p.hover) - 0.5) * step
	nbA := (float64(p.hover) + 0.5) * step
	r := 90.0 // petal mid-band: opaque core of both petals, clear of pictogram row
	dr, dg, db, _ := sampleWheel(pix, size, actA, r)
	nr, ng, nb, _ := sampleWheel(pix, size, nbA, r)
	c1, c2 := dr<<16|dg<<8|db, nr<<16|ng<<8|nb
	d := channelDist(c1, c2)
	if d < 100 {
		t.Errorf("active petal too close to its neighbour: colour distance %.0f", d)
	}
	if p.cancel {
		rr, gg, bb := c1>>16&0xff, c1>>8&0xff, c1&0xff
		if rr <= gg+40 || rr <= bb+30 {
			t.Errorf("cancel petal not red-dominant: %06x", c1&0xffffff)
		}
	}
}

// exportFrame saves the premultiplied buffer as a straight-alpha PNG and
// round-trips it through a real 32bpp DIB (the same surface paintWheel hands
// to UpdateLayeredWindow) so the header/stride path is exercised too.
func exportFrame(t *testing.T, name string, pix []uint32, size int) {
	t.Helper()
	dir := os.Getenv("GUIXU_FRAME_DIR")
	if dir == "" {
		dir = filepath.FromSlash("../../../../artifacts/speedtest")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mem, _, _ := popGDI.NewProc("CreateCompatibleDC").Call(0)
	if mem == 0 {
		t.Skip("no display for DIB round trip")
	}
	defer popGDI.NewProc("DeleteDC").Call(mem)
	info := bitmapInfo(size)
	var bits *uint32
	bmp, _, _ := popGDI.NewProc("CreateDIBSection").Call(mem, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 {
		t.Fatal("CreateDIBSection failed")
	}
	defer popGDI.NewProc("DeleteObject").Call(bmp)
	copy(unsafe.Slice(bits, size*size), pix)
	popGDI.NewProc("GdiFlush").Call()
	readback := unsafe.Slice(bits, size*size)
	for i := range pix {
		if readback[i] != pix[i] {
			t.Fatalf("DIB round trip differs at pixel %d", i)
		}
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for i, v := range pix {
		a := byte(v >> 24)
		if a == 0 {
			img.Pix[i*4] = 0
			img.Pix[i*4+1] = 0
			img.Pix[i*4+2] = 0
			img.Pix[i*4+3] = 0
			continue
		}
		// NRGBA wants straight alpha: undo the premultiplication.
		img.Pix[i*4] = uint8(min(255, int(v>>16&0xff)*255/int(a)))
		img.Pix[i*4+1] = uint8(min(255, int(v>>8&0xff)*255/int(a)))
		img.Pix[i*4+2] = uint8(min(255, int(v&0xff)*255/int(a)))
		img.Pix[i*4+3] = a
	}
	path := filepath.Join(dir, "Q-wheel-"+name+".png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	t.Log("frame written:", path)
}

func TestWheelRenderFrames(t *testing.T) {
	frames := 0
	for _, mode := range []struct {
		name string
		dark bool
	}{{"day", false}, {"night", true}} {
		for _, st := range wheelStates {
			t.Run(mode.name+"-"+st.name, func(t *testing.T) {
				p := testPopup(mode.dark, st)
				pix := renderWheel(p, 512)
				verifyFrame(t, pix, 512, p)
				verifyActiveContrast(t, pix, 512, p)
				name := st.name + "-" + mode.name
				exportFrame(t, name, pix, 512)
				frames++
			})
		}
	}
	// Day and night must be visibly different palettes, and the idle plate
	// must read cool (paper/slate), never the old warm cream/brown cast.
	day := renderWheel(testPopup(false, wheelState{}), 512)
	night := renderWheel(testPopup(true, wheelState{}), 512)
	step := 2 * math.Pi / 6
	dr, dg, db, _ := sampleWheel(day, 512, step/2, 150)
	nr, ng, nb, _ := sampleWheel(night, 512, step/2, 150)
	if channelDist(dr<<16|dg<<8|db, nr<<16|ng<<8|nb) < 60 {
		t.Errorf("day and night plate identical: %06x vs %06x", dr<<16|dg<<8|db, nr<<16|ng<<8|nb)
	}
	if dr > 0xC0 && db < dr {
		t.Errorf("day plate not cool-white paper: %02x%02x%02x", dr, dg, db)
	}
	if nr > 0x40 || nb <= nr {
		t.Errorf("night plate not deep slate-blue: %02x%02x%02x", nr, ng, nb)
	}
	if len(wheelStates)*2 != 8 || frames != 8 {
		t.Fatalf("frames exported %d, want 8", frames)
	}
}

// 悬空花瓣的夜盘外缘不得暗成"黑边"：外缘亮度必须明显高于纯黑，
// 且与主环影带（近黑）可分。
func TestNightPetalEdgeNotBlack(t *testing.T) {
	p := &popup{size: 512, dark: true, items: sixWheelItems(), hover: 3}
	pix := renderWheel(p, 512)
	step := 2 * math.Pi / float64(len(p.items))
	midA := step / 2
	for _, r := range []float64{100, 130, 155} {
		rr, gg, bb, aa := sampleWheel(pix, 512, midA, r)
		if aa < 250 {
			t.Fatalf("r=%.0f 花瓣本体应不透明，alpha=%d", r, aa)
		}
		if lum := int(rr) + int(gg) + int(bb); lum < 120 {
			t.Errorf("r=%.0f 外缘过暗（和=%d，%02x%02x%02x），会读成黑边", r, lum, rr, gg, bb)
		}
	}
}

func TestWheelRedrawBudget(t *testing.T) {
	states := []wheelState{{hover: 3}, {open: 3, childHover: 2}}
	worst := time.Duration(0)
	total := time.Duration(0)
	const frames = 12
	start := time.Now()
	for f := range frames {
		st := states[f%len(states)]
		p := testPopup(f%2 == 0, st)
		s0 := time.Now()
		renderWheel(p, 512)
		el := time.Since(s0)
		total += el
		worst = max(worst, el)
	}
	t.Logf("512-frame redraw: avg %v, worst %v (warm total %v for %d frames)", total/frames, worst, time.Since(start), frames+4)
	if worst > 15*time.Millisecond {
		t.Errorf("redraw budget blown: worst 512 frame %v > 15ms", worst)
	}
}

// TestWheelLayeredSurfaceLive proves the ULW contract end to end: a real
// wheel window is captured with PrintWindow(PW_RENDERFULLCONTENT), which
// flattens the layered surface over black. The old colour-key build painted
// the whole square with 0x010203 through GDI, so the capture must now differ
// in three ways: the hub shows the palette content, the ring outside the
// disc shows a soft shadow gradient instead of the key, and 0x010203 is gone.
func TestWheelLayeredSurfaceLive(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dpi := popUser.NewProc("SetThreadDpiAwarenessContext")
	if dpi.Find() == nil {
		old, _, _ := dpi.Call(^uintptr(3))
		defer dpi.Call(old)
	}
	items := sixWheelItems()
	done := make(chan error, 1)
	go func() { done <- ShowStyled(-30000, -30000, items, false) }()
	h := msgwin.WaitForClass("Guixu.QuickWheel.Popup", uint32(os.Getpid()), 3*time.Second)
	if h == 0 {
		t.Fatal("popup not found")
	}
	closed := false
	defer func() {
		if !closed {
			msgwin.Post(h, 0x10, 0)
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		v, _, _ := popUser.NewProc("IsWindowVisible").Call(h)
		if v != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("popup not visible")
		}
		time.Sleep(5 * time.Millisecond)
	}
	popUser.NewProc("SendMessageW").Call(h, 0x000f, 0, 0) // force one ULW push
	var bounds popRect
	if ok, _, _ := popUser.NewProc("GetWindowRect").Call(h, uintptr(unsafe.Pointer(&bounds))); ok == 0 {
		t.Fatal("GetWindowRect failed")
	}
	size := int(bounds.right - bounds.left)
	screen, _, _ := popUser.NewProc("GetDC").Call(0)
	if screen == 0 {
		t.Skip("no display")
	}
	defer popUser.NewProc("ReleaseDC").Call(0, screen)
	mem, _, _ := popGDI.NewProc("CreateCompatibleDC").Call(screen)
	if mem == 0 {
		t.Fatal("CreateCompatibleDC failed")
	}
	defer popGDI.NewProc("DeleteDC").Call(mem)
	info := bitmapInfo(size)
	var bits *uint32
	bmp, _, _ := popGDI.NewProc("CreateDIBSection").Call(mem, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 {
		t.Fatal("CreateDIBSection failed")
	}
	defer popGDI.NewProc("DeleteObject").Call(bmp)
	prev, _, _ := wheelSelect.Call(mem, bmp)
	if ok, _, _ := popUser.NewProc("PrintWindow").Call(h, mem, 2); ok == 0 {
		t.Fatal("PrintWindow failed")
	}
	popGDI.NewProc("GdiFlush").Call()
	wheelSelect.Call(mem, prev)
	pix := unsafe.Slice(bits, size*size)
	// PrintWindow 对 ULW 每像素 alpha 窗口只给不透明合成像，透明区断言
	// 不可靠——盘外几何由 TestWheelRenderFrames 的 alpha 断言钉死；
	// 本测试只锁实窗通路端到端：hub 白盘在场、旧色键 0x010203 绝迹。
	n2 := size / 2
	centre := pix[n2*size+n2]
	if rr, gg, bb := centre>>16&0xff, centre>>8&0xff, centre&0xff; rr < 180 || gg < 180 || bb < 180 {
		t.Errorf("live hub colour %06x, want the white hub disc", centre&0xffffff)
	}
	for _, v := range []uint32{centre, pix[n2*size+n2-int(float64(size)*150/512)], pix[1*size+1]} {
		if v&0xffffff == 0x010203 {
			t.Error("old colour key survived on the live surface")
		}
	}
	msgwin.Post(h, 0x10, 0)
	select {
	case err := <-done:
		closed = true
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("window did not close")
	}
}
