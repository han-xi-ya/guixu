package quickwheel

import (
	"testing"
	"unicode/utf16"
	"unsafe"
)

func testPopup() *popup {
	mk := func(label string, kids ...string) Item {
		it := Item{Label: label}
		for _, k := range kids {
			it.Children = append(it.Children, Item{Label: k})
		}
		return it
	}
	p := &popup{size: 512, ready: true, items: []Item{
		mk("应用"), mk("设置"), mk("传输", "上传", "下载", "端口", "日志"), mk("网络"), mk("记录"), mk("系统"),
	}}
	for i, it := range p.items {
		p.labels[i] = utf16.Encode([]rune(it.Label))
		for j, c := range it.Children {
			p.childLabels[i][j] = utf16.Encode([]rune(c.Label))
		}
	}
	return p
}

// renderShot paints the wheel offscreen through the production paintWheel
// path (2× supersample + colour-key box filter) and returns the 512×512 BGRA
// pixels plus a PNG copy for visual inspection via -v.
func renderShot(t *testing.T, p *popup) ([]uint32, func()) {
	t.Helper()
	dc, _, _ := popGDI.NewProc("CreateCompatibleDC").Call(0)
	info := bitmapInfo(512)
	var data *uint32
	bmp, _, _ := popGDI.NewProc("CreateDIBSection").Call(dc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&data)), 0, 0)
	if bmp == 0 {
		t.Fatal("CreateDIBSection")
	}
	prev, _, _ := wheelSelect.Call(dc, bmp)
	paintWheel(dc, p)
	popGDI.NewProc("GdiFlush").Call()
	pix := unsafe.Slice(data, 512*512)
	out := func() {
		wheelSelect.Call(dc, prev)
		popGDI.NewProc("DeleteObject").Call(bmp)
		popGDI.NewProc("DeleteDC").Call(dc)
	}
	return pix, out
}

func near(c uint32, rgb [3]int, tol int) bool {
	for i, want := range rgb {
		got := int(c >> (16 - 8*i) & 0xff)
		if got < want-tol || got > want+tol {
			return false
		}
	}
	return true
}

func TestWheelRender(t *testing.T) {
	p := testPopup()
	const key = 0x030201
	p.dark, p.hover, p.open, p.childHover, p.cancel, p.animT0 = false, 0, 0, 0, false, 0
	pix, done := renderShot(t, p)
	if pix[8*512+8]&0xffffff != key {
		t.Errorf("corner must be colour key, got %06x", pix[8*512+8]&0xffffff)
	}
	if !near(pix[256*512+256-40], [3]int{0xfd, 0xfe, 0xff}, 12) && !near(pix[256*512+256-40], [3]int{0xf8, 0xfb, 0xfd}, 12) {
		t.Errorf("day hub not light: %06x", pix[256*512+256-40]&0xffffff)
	}
	if pix[256*512+256+120]&0xffffff == key {
		t.Error("day petal missing (key colour on petal)")
	}
	if gpUsable && near(pix[256*512+256+140], [3]int{0xff, 0xff, 0xff}, 4) && near(pix[256*512+256-140], [3]int{0xff, 0xff, 0xff}, 4) {
		t.Error("GDI+ gradient not applied (flat white face)")
	}
	p.open, p.childHover, p.animT0 = 3, 2, 0
	pix2, done2 := renderShot(t, p)
	// 150° 方向 r=230：子环床（传输组的张角 102..198°）
	if pix2[455*512+371]&0xffffff == key {
		t.Errorf("child ring bed missing at 150° r=230: %06x", pix2[455*512+371]&0xffffff)
	}
	p.dark, p.open, p.childHover = true, 3, 2
	pix3, done3 := renderShot(t, p)
	if !near(pix3[256*512+256+140], [3]int{0x28, 0x30, 0x38}, 26) {
		t.Errorf("night face not slate: %06x", pix3[256*512+256+140]&0xffffff)
	}
	if near(pix3[256*512+256+140], [3]int{0xf8, 0xfb, 0xfd}, 20) {
		t.Error("night palette not applied (day colours leaked)")
	}
	done()
	done2()
	done3()
}
