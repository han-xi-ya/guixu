//go:build windows

package quickwheel

import "unsafe"

// Top-down 32-bit BI_RGB. The header is also used directly by StretchDIBits.
type wheelBitmapInfo struct {
	size          uint32
	width, height int32
	planes, bits  uint16
	fields        [6]uint32
}

func bitmapInfo(n int) wheelBitmapInfo {
	return wheelBitmapInfo{size: 40, width: int32(n), height: -int32(n), planes: 1, bits: 32}
}

func paintWheel(dc uintptr, p *popup) {
	size := p.size
	// 必须离屏整帧 + 一次上屏：drawWheel 开头会把整窗 FillRect 成键色，
	// 直接在窗口 DC 上画会让 DWM 有机会呈现"整窗透明"的中间帧——
	// 用户看到的正是切扇区时全盘闪烁。gpUsable 时 1× 离屏（GDI+ 自带
	// AA，免 2× 超采样与盒滤波），否则走老 2× 路径。
	if gpUsable {
		mem, _, _ := popGDI.NewProc("CreateCompatibleDC").Call(dc)
		if mem == 0 {
			drawWheel(dc, p, size)
			return
		}
		defer popGDI.NewProc("DeleteDC").Call(mem)
		info := bitmapInfo(size)
		var data *uint32
		bmp, _, _ := popGDI.NewProc("CreateDIBSection").Call(mem, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&data)), 0, 0)
		if bmp == 0 {
			drawWheel(dc, p, size)
			return
		}
		defer popGDI.NewProc("DeleteObject").Call(bmp)
		prev, _, _ := wheelSelect.Call(mem, bmp)
		drawWheel(mem, p, size)
		popGDI.NewProc("GdiFlush").Call()
		s := uintptr(size)
		popGDI.NewProc("BitBlt").Call(dc, 0, 0, s, s, mem, 0, 0, 0x00CC0020)
		wheelSelect.Call(mem, prev)
		return
	}
	if size > 1024 {
		drawWheel(dc, p, size)
		return
	}
	mem, _, _ := popGDI.NewProc("CreateCompatibleDC").Call(dc)
	if mem == 0 {
		drawWheel(dc, p, size)
		return
	}
	defer popGDI.NewProc("DeleteDC").Call(mem)
	n := size * 2
	info := bitmapInfo(n)
	var data *uint32
	bmp, _, _ := popGDI.NewProc("CreateDIBSection").Call(mem, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&data)), 0, 0)
	if bmp == 0 {
		drawWheel(dc, p, size)
		return
	}
	defer popGDI.NewProc("DeleteObject").Call(bmp)
	prev, _, _ := wheelSelect.Call(mem, bmp)
	drawWheel(mem, p, n)
	popGDI.NewProc("GdiFlush").Call()
	wheelSelect.Call(mem, prev)

	// Resolve each four-sample square in place. The layered window uses
	// a binary color key: never mix that key into an otherwise opaque edge.
	pix := unsafe.Slice(data, n*n)
	const key = 0x030201
	for y := range size {
		row := y * 2 * n
		for x := range size {
			i := row + 2*x
			a, b, c, d := pix[i]&0xffffff, pix[i+1]&0xffffff, pix[i+n]&0xffffff, pix[i+n+1]&0xffffff
			color := a
			if a != b || a != c || a != d {
				var r, g, bl, k uint32
				for _, s := range [...]uint32{a, b, c, d} {
					if s != key {
						r += s >> 16
						g += (s >> 8) & 255
						bl += s & 255
						k++
					}
				}
				color = key
				if k >= 2 {
					color = (r/k)<<16 | (g/k)<<8 | bl/k
				}
			}
			pix[y*size+x] = color
		}
	}
	info = bitmapInfo(size)
	s := uintptr(size)
	popGDI.NewProc("StretchDIBits").Call(dc, 0, 0, s, s, 0, 0, s, s, uintptr(unsafe.Pointer(data)), uintptr(unsafe.Pointer(&info)), 0, 0xcc0020)
}
