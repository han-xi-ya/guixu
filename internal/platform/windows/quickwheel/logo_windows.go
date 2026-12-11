//go:build windows

package quickwheel

import "unsafe"

// Bitmap is premultiplied BGRA artwork: Side pixels to a square, top row first,
// Stride bytes between rows. The UI layer hands embedded catalog artwork to the
// wheel in this shape because GDI cannot decode a ui.Bitmap.
type Bitmap struct {
	Pix    []byte
	Side   int
	Stride int
}

var popCreateIcon = popUser.NewProc("CreateIcon")

// sectorIcon picks the picture for one sector: the executable's shell icon first,
// then the entry's own artwork, so a hosted application is not left on a generic
// pictogram. Zero keeps the sector on its fallback glyph.
func sectorIcon(item Item, comReady bool) uintptr {
	if comReady && item.Path != "" {
		if icon := appIcon(item.Path); icon != 0 {
			return icon
		}
	}
	return bitmapIcon(item.Logo)
}

// bitmapIcon copies artwork into an owned 32-bit icon. GDI wants the colour mask
// bottom-up, and an empty AND mask leaves the alpha channel to do the blending.
func bitmapIcon(b *Bitmap) uintptr {
	if b == nil || b.Side < 2 || b.Stride < b.Side*4 || len(b.Pix) < b.Stride*(b.Side-1)+b.Side*4 {
		return 0
	}
	square := b.Side * 4
	xor := make([]byte, square*b.Side)
	for row := range b.Side {
		src := b.Pix[row*b.Stride:]
		copy(xor[(b.Side-1-row)*square:], src[:square])
	}
	and := make([]byte, ((b.Side+31)/32)*4*b.Side)
	icon, _, _ := popCreateIcon.Call(0, uintptr(b.Side), uintptr(b.Side), 1, 32,
		uintptr(unsafe.Pointer(&and[0])), uintptr(unsafe.Pointer(&xor[0])))
	return icon
}
