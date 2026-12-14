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
	// GDI+ 已按解析边缘抗锯齿，2× 超采样只会把每帧成本翻四倍（640 盘
	// 1280² 软渲染约 20ms），动画期间重绘排队即闪烁——直通 1× 绘制。
	// 色键边界由 discPx 硬底承担，AA 边缘不会混入键色。
	if gpUsable || size > 1024 {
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
