//go:build windows

package quickwheel

import "unsafe"

// Top-down 32-bit BI_RGB. The header doubles as the layered-window surface
// description; the pixel buffer it wraps is always premultiplied BGRA.
type wheelBitmapInfo struct {
	size          uint32
	width, height int32
	planes, bits  uint16
	compression   uint32
	sizeImage     uint32
	xPerMeter     int32
	yPerMeter     int32
	clrUsed       uint32
	clrImportant  uint32
}

func bitmapInfo(n int) wheelBitmapInfo {
	return wheelBitmapInfo{size: 40, width: int32(n), height: -int32(n), planes: 1, bits: 32}
}

var (
	wheelULW      = popUser.NewProc("UpdateLayeredWindow")
	wheelRect     = popUser.NewProc("GetWindowRect")
	wheelScreenDC = popUser.NewProc("GetDC")
	wheelRelDC    = popUser.NewProc("ReleaseDC")
	wheelDIB      = popGDI.NewProc("CreateDIBSection")
	wheelMemDC    = popGDI.NewProc("CreateCompatibleDC")
	wheelKillDC   = popGDI.NewProc("DeleteDC")
)

type wheelPoint struct{ x, y int32 }

// blendFunction mirrors BLENDFUNCTION: AC_SRC_OVER with per-pixel alpha, the
// mode that retires the old 0x010203 colour key so gradients and the outer
// soft shadow survive to the desktop compositor.
type blendFunction struct{ op, flags, alpha, srcAlpha byte }

// paintWheel renders one frame and hands the whole surface to the compositor.
// The colour key is gone: UpdateLayeredWindow with AC_SRC_ALPHA is the only
// path, so every edge is true per-pixel alpha.
func paintWheel(h uintptr, p *popup) {
	size := p.size
	pix := renderWheel(p, size)
	screen, _, _ := wheelScreenDC.Call(0)
	if screen == 0 {
		return
	}
	defer wheelRelDC.Call(0, screen)
	mem, _, _ := wheelMemDC.Call(screen)
	if mem == 0 {
		return
	}
	defer wheelKillDC.Call(mem)
	info := bitmapInfo(size)
	var bits *uint32
	bmp, _, _ := wheelDIB.Call(mem, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 {
		return
	}
	defer wheelDelete.Call(bmp)
	copy(unsafe.Slice(bits, size*size), pix)
	prev, _, _ := wheelSelect.Call(mem, bmp)
	defer wheelSelect.Call(mem, prev)
	var bounds popRect
	if ok, _, _ := wheelRect.Call(h, uintptr(unsafe.Pointer(&bounds))); ok == 0 {
		return
	}
	dst := wheelPoint{bounds.left, bounds.top}
	src := wheelPoint{}
	sz := wheelPoint{int32(size), int32(size)}
	blend := blendFunction{0, 0, 255, 2} // AC_SRC_OVER, ULW_ALPHA, AC_SRC_ALPHA
	wheelULW.Call(h, screen, uintptr(unsafe.Pointer(&dst)), uintptr(unsafe.Pointer(&sz)),
		mem, uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), 2)
}
