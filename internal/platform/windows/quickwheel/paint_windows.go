//go:build windows

package quickwheel

import (
	"math"
	"syscall"
	"unsafe"
)

type wheelPoint struct{ x, y int32 }

// Colors are GDI COLORREFs (BGR).
type wheelPaint struct{ edge, disc, rim, petal, border, active, accent, hub, ink, tick uintptr }

var (
	dayWheel      = wheelPaint{0xb8aa98, 0xf1ece4, 0xe3d9cd, 0xfefcf8, 0xd5cbbf, 0xf4dfac, 0x70551a, 0xfffdfa, 0x342c22, 0xb9aea0}
	nightWheel    = wheelPaint{0x645749, 0x302922, 0x40372e, 0x463b30, 0x54483c, 0x796044, 0xf8d9a6, 0x40362d, 0xf5f0e8, 0x817363}
	wheelPolygon  = popGDI.NewProc("Polygon")
	wheelSelect   = popGDI.NewProc("SelectObject")
	wheelColor    = popGDI.NewProc("SetDCBrushColor")
	wheelEllipse  = popGDI.NewProc("Ellipse")
	wheelText     = popUser.NewProc("DrawTextW")
	wheelIcon     = popUser.NewProc("DrawIconEx")
	wheelFace, _  = syscall.UTF16PtrFromString("Microsoft YaHei UI")
	symbolFace, _ = syscall.UTF16PtrFromString("Segoe MDL2 Assets")
)

func drawWheel(dc uintptr, p *popup, size int) {
	c := dayWheel
	if p.dark {
		c = nightWheel
	}
	save, _, _ := popGDI.NewProc("SaveDC").Call(dc)
	scale := float64(size) / 512
	px := func(v float64) int32 { return int32(math.Round(v * scale)) }
	makeFont := func(height int32, weight uintptr, face *uint16) uintptr {
		h, _, _ := popGDI.NewProc("CreateFontW").Call(uintptr(-px(float64(height))), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(face)))
		return h
	}
	font := makeFont(13, 500, wheelFace)
	symbol := makeFont(21, 400, symbolFace)
	title := makeFont(16, 600, wheelFace)
	caption := makeFont(13, 500, wheelFace)
	defer func() {
		popGDI.NewProc("RestoreDC").Call(dc, save)
		for _, h := range [...]uintptr{font, symbol, title, caption} {
			if h != 0 {
				popGDI.NewProc("DeleteObject").Call(h)
			}
		}
	}()
	wheelSelect.Call(dc, font)
	stock := popGDI.NewProc("GetStockObject")
	brush, _, _ := stock.Call(18)
	pen, _, _ := stock.Call(8) // NULL_PEN
	wheelSelect.Call(dc, brush)
	wheelSelect.Call(dc, pen)
	wheelColor.Call(dc, 0x010203)
	rc := popRect{0, 0, int32(size), int32(size)}
	popUser.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&rc)), brush)
	popGDI.NewProc("SetTextColor").Call(dc, c.ink)
	popGDI.NewProc("SetBkMode").Call(dc, 1)
	point := func(a, r float64) wheelPoint {
		s, co := math.Sincos(a)
		return wheelPoint{px(256 + r*s), px(256 - r*co)}
	}
	disc := func(r float64, color uintptr) {
		wheelColor.Call(dc, color)
		lo, hi := uintptr(px(256-r)), uintptr(px(256+r))
		wheelEllipse.Call(dc, lo, lo, hi, hi)
	}
	// Tessellate the two concentric arcs into one closed annular sector.
	var vertices [260]wheelPoint
	band := func(a, b, inner, outer float64, color uintptr) {
		n := max(1, int(math.Ceil((b-a)*20)))
		for j := range n + 1 {
			t := a + (b-a)*float64(j)/float64(n)
			vertices[j] = point(t, outer)
			vertices[2*n+1-j] = point(t, inner)
		}
		wheelColor.Call(dc, color)
		wheelPolygon.Call(dc, uintptr(unsafe.Pointer(&vertices[0])), uintptr(2*n+2))
	}
	text := func(pt wheelPoint, half float64, label []uint16) {
		if len(label) == 0 {
			return
		}
		box := popRect{pt.x - px(half), pt.y - px(11), pt.x + px(half), pt.y + px(11)}
		wheelText.Call(dc, uintptr(unsafe.Pointer(&label[0])), uintptr(len(label)), uintptr(unsafe.Pointer(&box)), 0x8825)
	}
	tile := func(a, b, ri, ro, pad float64, on bool, label []uint16, icon uintptr, item Item) {
		border, fill := c.border, c.petal
		if on {
			border, fill = c.accent, c.active
		}
		band(a+pad, b-pad, ri-1.4, ro+1.4, border)
		band(a+pad+.006, b-pad-.006, ri, ro, fill)
		// A narrow outer lip separates the tile face from the recessed track.
		lip := 1.4
		if on {
			lip = 3
		}
		band(a+pad+.012, b-pad-.012, ro-lip, ro, border)
		pt := point((a+b)/2, (ri+ro)/2)
		child := ri > 170
		iconY, labelY, iconSize := -10.0, 12.0, 24.0
		if child {
			iconY, labelY, iconSize = -11, 13, 21
		}
		if icon != 0 {
			side := px(iconSize)
			wheelIcon.Call(dc, uintptr(pt.x-side/2), uintptr(pt.y+px(iconY)-side/2), icon, uintptr(side), uintptr(side), 0, 0, 3)
		} else {
			glyph := wheelGlyph(item)
			wheelSelect.Call(dc, symbol)
			popGDI.NewProc("SetTextColor").Call(dc, c.accent)
			text(wheelPoint{pt.x, pt.y + px(iconY)}, 17, []uint16{glyph})
			wheelSelect.Call(dc, font)
			popGDI.NewProc("SetTextColor").Call(dc, c.ink)
		}
		pt.y += px(labelY)
		half := min((ro-ri)/2+4, (ri+ro)/2*math.Sin(min((b-a)/2-pad, math.Pi/2))-3)
		if child {
			// Fit the horizontal text line inside the curved face, not its
			// radial thickness. Check both edges of the text's ink band.
			s, co := math.Sincos((a + b) / 2)
			x, y := (ri+ro)/2*s, -(ri+ro)/2*co+labelY
			s0, c0 := math.Sincos(a + pad)
			s1, c1 := math.Sincos(b - pad)
			room := func(dir float64) float64 {
				for w := 45.0; w > 0; w-- {
					u := x + dir*w
					near := max(0.0, math.Abs(y)-7)
					far := math.Abs(y) + 7
					if u*u+near*near >= (ri+4)*(ri+4) && u*u+far*far <= (ro-5)*(ro-5) &&
						u*c0+y*s0-7*math.Abs(s0) >= 4 && -u*c1-y*s1-7*math.Abs(s1) >= 4 {
						return w
					}
				}
				return 0
			}
			left, right := room(-1), room(1)
			pt.x += px((right - left) / 2)
			half = (left + right) / 2
		}
		text(pt, half, label)
		if len(item.Children) > 0 {
			band((a+b)/2-.03, (a+b)/2+.03, ro-6, ro-3, c.accent)
		}
	}
	disc(170, c.edge)
	disc(168, c.rim)
	disc(162, c.disc)
	active := p.hover
	if active == 0 {
		active = p.open
	}
	step := 2 * math.Pi / float64(len(p.items))
	for i, item := range p.items {
		a := (float64(i) + 0.5) * step
		tile(a-step/2, a+step/2, 80, 158, .028, i+1 == active, p.labels[i], p.icons[i], item)
		if i+1 == active {
			band(a-step/2+.07, a+step/2-.07, 164, 168, c.accent)
		}
	}
	if p.open > 0 {
		i := p.open - 1
		n := len(p.items[i].Children)
		start, _ := capAngles(i, n, 0, len(p.items))
		_, end := capAngles(i, n, n-1, len(p.items))
		band(start, end, 171, 240, c.rim)
		for j := range n {
			a, b := capAngles(i, n, j, len(p.items))
			tile(a, b, 173, 238, .019, j+1 == p.childHover, p.childLabels[i][j], p.childIcons[i][j], p.items[i].Children[j])
		}
	}
	disc(65, c.border)
	disc(64, c.hub)
	for i := range p.items {
		tint := c.tick
		if i+1 == active {
			tint = c.accent
		}
		a := (float64(i) + 0.5) * step
		band(a-.025, a+.025, 58, 61, tint)
	}
	label := []uint16{'快', '捷', '轮', '盘'}
	hint := []uint16{'移', '向', '条', '目', '选', '择'}
	actionHint := func(item Item) []uint16 {
		if item.Run == nil {
			return []uint16{'预', '览', '不', '执', '行'}
		}
		return []uint16{'点', '击', '启', '动'}
	}
	if p.cancel {
		label = []uint16{'取', '消'}
		hint = []uint16{'点', '击', '关', '闭'}
	} else if p.open > 0 && p.childHover > 0 {
		label = p.childLabels[p.open-1][p.childHover-1]
		hint = actionHint(p.items[p.open-1].Children[p.childHover-1])
	} else if active > 0 {
		label = p.labels[active-1]
		hint = actionHint(p.items[active-1])
		if len(p.items[active-1].Children) != 0 {
			hint = []uint16{'移', '向', '子', '项'}
		}
	}
	wheelSelect.Call(dc, title)
	text(point(0, 11), 54, label)
	wheelSelect.Call(dc, caption)
	popGDI.NewProc("SetTextColor").Call(dc, c.accent)
	text(point(math.Pi, 15), 50, hint)
}
