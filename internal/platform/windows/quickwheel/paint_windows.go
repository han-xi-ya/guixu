//go:build windows

package quickwheel

import (
	"math"
	"sync"
	"syscall"
	"unsafe"
)

type wheelPoint struct{ x, y int32 }

// gpPointF is a GDI+ PointF (two float32).
type gpPointF struct{ x, y float32 }

// wheelPaint is the GDI+ ARGB palette (0xAARRGGBB). The window mechanism is
// untouched (layered + colour key + 2× supersample downsample); GDI+ only
// rasterises inside the already-opaque disc bed, so anti-aliased edges blend
// against real colours and never mix the key colour into a visible fringe.
type wheelPaint struct {
	edge, discIn, discOut, rim, petalIn, petalOut, border,
	activeIn, activeOut, accent, hubIn, hubOut, ink, tick, warn uint32
}

// day follows the 归墟 cool-paper tokens; night keeps the v0.1.0 slate-warm
// family. Values derive from the original COLORREF palette, converted and
// extended with gradient endpoints.
var (
	dayWheel = wheelPaint{
		edge: 0xff98aab8, discIn: 0xfff8fbfd, discOut: 0xffdfe9ef, rim: 0xffcdd9e3,
		petalIn: 0xffffffff, petalOut: 0xffeef4f8, border: 0xffbfcbd5,
		activeIn: 0xffd9edfc, activeOut: 0xffa8d4f0, accent: 0xff1a5570,
		hubIn: 0xfffdfefe, hubOut: 0xffe9f0f5, ink: 0xff222c34, tick: 0xffa0aeb9,
		warn: 0xffc2453d,
	}
	nightWheel = wheelPaint{
		edge: 0xff495764, discIn: 0xff283038, discOut: 0xff1d232a, rim: 0xff2e3740,
		petalIn: 0xff3a4654, petalOut: 0xff2e3946, border: 0xff3c4854,
		activeIn: 0xff55789a, activeOut: 0xff446079, accent: 0xffa6d9f8,
		hubIn: 0xff35404c, hubOut: 0xff2d3640, ink: 0xffe8f0f5, tick: 0xff637381,
		warn: 0xfff08a80,
	}
)

// ref converts an ARGB palette entry to a GDI COLORREF (BGR, alpha dropped).
func ref(a uint32) uintptr {
	return uintptr(a&0xff)<<16 | uintptr(a&0xff00) | uintptr(a>>16&0xff)
}

// fade scales the alpha channel of an ARGB colour (GDI+ straight alpha).
func fade(c uint32, alpha float64) uint32 {
	a := uint32(alpha*float64(c>>24&0xff) + 0.5)
	return a<<24 | c&0x00ffffff
}

var (
	wheelPolygon  = popGDI.NewProc("Polygon")
	wheelSelect   = popGDI.NewProc("SelectObject")
	wheelColor    = popGDI.NewProc("SetDCBrushColor")
	wheelEllipse  = popGDI.NewProc("Ellipse")
	wheelText     = popUser.NewProc("DrawTextW")
	wheelFace, _  = syscall.UTF16PtrFromString("Microsoft YaHei UI")
	symbolFace, _ = syscall.UTF16PtrFromString("Segoe MDL2 Assets")
)

var (
	gdiplus       = syscall.NewLazyDLL("gdiplus.dll")
	gpStartup     = gdiplus.NewProc("GdiplusStartup")
	gpFromHDC     = gdiplus.NewProc("GdipCreateFromHDC")
	gpSmooth      = gdiplus.NewProc("GdipSetSmoothingMode")
	gpNewPath     = gdiplus.NewProc("GdipCreatePath")
	gpResetPath   = gdiplus.NewProc("GdipResetPath")
	gpDelPath     = gdiplus.NewProc("GdipDeletePath")
	gpAddLine2    = gdiplus.NewProc("GdipAddPathLine2")
	gpAddEllipse  = gdiplus.NewProc("GdipAddPathEllipse")
	gpClose       = gdiplus.NewProc("GdipClosePathFigure")
	gpLineBrush   = gdiplus.NewProc("GdipCreateLineBrush")
	gpFillEllipse = gdiplus.NewProc("GdipFillEllipse")
	gpGradCenter  = gdiplus.NewProc("GdipSetPathGradientCenterColor")
	gpGradAround  = gdiplus.NewProc("GdipSetPathGradientSurroundColorsWithCount")
	gpGradPoint   = gdiplus.NewProc("GdipSetPathGradientCenterPoint")
	gpSolid       = gdiplus.NewProc("GdipCreateSolidFill")
	gpDelBrush    = gdiplus.NewProc("GdipDeleteBrush")
	gpFill        = gdiplus.NewProc("GdipFillPath")
	gpNewPen      = gdiplus.NewProc("GdipCreatePen1")
	gpDelPen      = gdiplus.NewProc("GdipDeletePen")
	gpPenWidth    = gdiplus.NewProc("GdipSetPenWidth")
	gpPenJoin     = gdiplus.NewProc("GdipSetPenLineJoin")
	gpDraw        = gdiplus.NewProc("GdipDrawPath")
	gpDisposeGfx  = gdiplus.NewProc("GdipDisposeImage")
)

var (
	gpOnce   sync.Once
	gpToken  uintptr
	gpUsable bool
)

func gdiplusInit() {
	gpOnce.Do(func() {
		// GdiplusStartupInput {version, debugCb, suppressBT, suppressEC}
		var in struct {
			version uint32
			_       uint32
			cb      uintptr
			bt      int32
			ec      int32
		}
		in.version = 1
		if r, _, _ := gpStartup.Call(uintptr(unsafe.Pointer(&gpToken)), uintptr(unsafe.Pointer(&in)), 0); r == 0 {
			gpUsable = true
		}
	})
}

// tileSpec carries one sector's geometry for both the shape and the ink pass.
type tileSpec struct {
	a, b, ri, ro, pad float64
	on                bool
	glow              float64 // 激活弧亮度 0..1（缓动与回落）
	ink               bool    // draw icon/label (child ring fades in first)
	children          bool    // main-ring tile: gets the expand chevron
	label             []uint16
	icon              uintptr
	item              Item
}

// childEase is the 0..1 ease-out progress of the child-ring expand animation.
func childEase(p *popup) float64 {
	if p.animT0 == 0 {
		return 1
	}
	tick, _, _ := popKernel.NewProc("GetTickCount64").Call()
	t := float64(uint64(tick)-p.animT0) / 140
	switch {
	case t >= 1:
		return 1
	case t <= 0:
		return 0.02
	}
	return 1 - math.Pow(1-t, 3)
}

func drawWheel(dc uintptr, p *popup, size int) {
	c := dayWheel
	if p.dark {
		c = nightWheel
	}
	save, _, _ := popGDI.NewProc("SaveDC").Call(dc)
	scale := float64(size) / 512
	px := func(v float64) int32 { return int32(math.Round(v * scale)) }
	fx := func(v float64) float32 { return float32(v * scale) }
	makeFont := func(height int32, weight uintptr, face *uint16) uintptr {
		h, _, _ := popGDI.NewProc("CreateFontW").Call(uintptr(-px(float64(height))), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(face)))
		return h
	}
	font := makeFont(15, 500, wheelFace)
	symbol := makeFont(24, 400, symbolFace)
	title := makeFont(18, 600, wheelFace)
	caption := makeFont(14, 500, wheelFace)
	defer func() {
		popGDI.NewProc("RestoreDC").Call(dc, save)
		for _, h := range [...]uintptr{font, symbol, title, caption} {
			if h != 0 {
				popGDI.NewProc("DeleteObject").Call(h)
			}
		}
	}()
	point := func(a, r float64) wheelPoint {
		s, co := math.Sincos(a)
		return wheelPoint{px(256 + r*s), px(256 - r*co)}
	}

	// ── GDI 硬底：键色背景 + 不透明盘坯（GDI+ 的 AA 边缘对着它混合，色键安全）
	stock := popGDI.NewProc("GetStockObject")
	brush, _, _ := stock.Call(18)
	pen, _, _ := stock.Call(8) // NULL_PEN
	wheelSelect.Call(dc, brush)
	wheelSelect.Call(dc, pen)
	wheelColor.Call(dc, 0x010203)
	rc := popRect{0, 0, int32(size), int32(size)}
	popUser.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&rc)), brush)
	discPx := func(r float64, color uintptr) {
		wheelColor.Call(dc, color)
		lo, hi := uintptr(px(256-r)), uintptr(px(256+r))
		wheelEllipse.Call(dc, lo, lo, hi, hi)
	}
	var vertices [260]wheelPoint
	bandPx := func(a, b, inner, outer float64, color uintptr) {
		n := max(1, int(math.Ceil((b-a)*20)))
		for j := range n + 1 {
			t := a + (b-a)*float64(j)/float64(n)
			vertices[j] = point(t, outer)
			vertices[2*n+1-j] = point(t, inner)
		}
		wheelColor.Call(dc, color)
		wheelPolygon.Call(dc, uintptr(unsafe.Pointer(&vertices[0])), uintptr(2*n+2))
	}
	discPx(172, ref(c.rim)) // 盘坯：盘缘 AA 之下无键色
	e := childEase(p)
	step := 2 * math.Pi / float64(len(p.items))
	active := p.hover
	if active == 0 {
		active = p.open
	}
	if p.open > 0 && e > 0 && p.open <= len(p.items) {
		i := p.open - 1
		n := len(p.items[i].Children)
		start, _ := capAngles(i, n, 0, len(p.items))
		_, end := capAngles(i, n, n-1, len(p.items))
		bandPx(start, end, 169, 169+80*e, ref(c.rim))
	}

	// ── 扇区清单（形状与文字两轮共用）
	var tiles []tileSpec
	// 激活瓣外扩走 90ms 缓动（新瓣长出、旧瓣回落），瞬跳会闪。
	ht := p.hoverEase()
	for i, item := range p.items {
		a := (float64(i) + 0.5) * step
		ro, glow := 158.0, 0.0
		switch i + 1 {
		case active:
			ro, glow = 158+3*ht, ht
		case p.hoverPrev:
			if ht < 1 {
				ro, glow = 161-3*ht, 1-ht
			}
		}
		tiles = append(tiles, tileSpec{a - step/2, a + step/2, 80, ro, .028,
			i+1 == active, glow, true, true, p.labels[i], p.icons[i], item})
	}
	if p.open > 0 && e > 0.02 && p.open <= len(p.items) {
		i := p.open - 1
		n := len(p.items[i].Children)
		for j := range n {
			a, b := capAngles(i, n, j, len(p.items))
			tiles = append(tiles, tileSpec{a, b, 171, 171 + 75*e, .017,
				j+1 == p.childHover, 0, e > 0.55, false,
				p.childLabels[i][j], p.childIcons[i][j], p.items[i].Children[j]})
		}
	}

	// ── GDI+ 形状层
	gdiplusInit()
	var g uintptr
	if gpUsable {
		if r, _, _ := gpFromHDC.Call(dc, uintptr(unsafe.Pointer(&g))); r != 0 {
			g = 0
		}
	}
	if g != 0 {
		defer gpDisposeGfx.Call(g)
		gpSmooth.Call(g, 2) // AntiAlias
		var pth uintptr
		gpNewPath.Call(0, uintptr(unsafe.Pointer(&pth)))
		defer gpDelPath.Call(pth)
		bandPath := func(a, b, ri, ro float64) {
			gpResetPath.Call(pth)
			n := max(1, int(math.Ceil((b-a)*20)))
			var pts [260]gpPointF
			for j := range n + 1 {
				t := a + (b-a)*float64(j)/float64(n)
				s, co := math.Sincos(t)
				pts[j] = gpPointF{fx(256 + ro*s), fx(256 - ro*co)}
				pts[2*n+1-j] = gpPointF{fx(256 + ri*s), fx(256 - ri*co)}
			}
			gpAddLine2.Call(pth, uintptr(unsafe.Pointer(&pts[0])), uintptr(2*n+2))
			gpClose.Call(pth)
		}
		// 本机 gdiplus 精简面：GdipCreateLineBrush2 缺失、路径渐变环绕色接口
		// 一律 InvalidParameter、WrapMode 只认 Tile(0)。统一用沿方向的线性
		// 渐变（带面投影恒在 [0,1] 内，Tile 不会重复出带）。
		lineGrad := func(p0, p1 gpPointF, in, out uint32) uintptr {
			var br uintptr
			if r, _, _ := gpLineBrush.Call(uintptr(unsafe.Pointer(&p0)), uintptr(unsafe.Pointer(&p1)), uintptr(in), uintptr(out), 0, uintptr(unsafe.Pointer(&br))); r != 0 || br == 0 {
				br = 0
				gpSolid.Call(uintptr(in), uintptr(unsafe.Pointer(&br)))
			}
			return br
		}
		fillGrad := func(a, b, ri, ro float64, in, out uint32) {
			bandPath(a, b, ri, ro)
			m := (a + b) / 2
			br := lineGrad(gpPointF{fx(256 + ri*math.Sin(m)), fx(256 - ri*math.Cos(m))},
				gpPointF{fx(256 + ro*math.Sin(m)), fx(256 - ro*math.Cos(m))}, in, out)
			gpFill.Call(g, br, pth)
			gpDelBrush.Call(br)
		}
		fillSheen := func(r float64, in, out uint32) {
			br := lineGrad(gpPointF{fx(256), fx(256 - r)}, gpPointF{fx(256), fx(256 + r)}, in, out)
			f32 := func(v float64) uintptr { return uintptr(math.Float32bits(fx(v))) }
			gpFillEllipse.Call(g, br, f32(256-r), f32(256-r), f32(2*r), f32(2*r))
			gpDelBrush.Call(br)
		}
		fillSolid := func(a, b, ri, ro float64, col uint32) {
			bandPath(a, b, ri, ro)
			var br uintptr
			gpSolid.Call(uintptr(col), uintptr(unsafe.Pointer(&br)))
			gpFill.Call(g, br, pth)
			gpDelBrush.Call(br)
		}
		stroke := func(a, b, ri, ro float64, col uint32, w float32) {
			bandPath(a, b, ri, ro)
			var pn uintptr
			if r, _, _ := gpNewPen.Call(uintptr(col), uintptr(math.Float32bits(w)), 0, uintptr(unsafe.Pointer(&pn))); r != 0 {
				return
			}
			gpPenJoin.Call(pn, 2) // Round
			gpDraw.Call(g, pn, pth)
			gpDelPen.Call(pn)
		}
		// 盘面竖向光泽渐变 + 缘环
		fillSheen(170, c.discIn, c.discOut)
		{
			gpResetPath.Call(pth)
			gpAddEllipse.Call(pth, uintptr(math.Float32bits(fx(256-170))), uintptr(math.Float32bits(fx(256-170))),
				uintptr(math.Float32bits(fx(340))), uintptr(math.Float32bits(fx(340))))
			var pn uintptr
			gpNewPen.Call(uintptr(c.rim), uintptr(math.Float32bits(2)), 0, uintptr(unsafe.Pointer(&pn)))
			gpDraw.Call(g, pn, pth)
			gpDelPen.Call(pn)
		}
		for _, t := range tiles {
			alpha := 1.0
			if t.ri > 170 {
				alpha = min(1, e*1.2)
			}
			border, in, out := fade(c.border, alpha), fade(c.petalIn, alpha), fade(c.petalOut, alpha)
			lip := c.border
			if t.on {
				border, in, out = fade(c.accent, alpha), fade(c.activeIn, alpha), fade(c.activeOut, alpha)
				lip = fade(c.accent, alpha)
			}
			if t.ri < 170 && p.cancel {
				in = fade(c.warn, alpha*0.35)
			}
			fillGrad(t.a+t.pad, t.b-t.pad, t.ri, t.ro, in, out)
			stroke(t.a+t.pad, t.b-t.pad, t.ri, t.ro, border, 1.5)
			l := 1.4
			if t.on {
				l = 3
			}
			fillSolid(t.a+t.pad+.012, t.b-t.pad-.012, t.ro-l, t.ro, lip)
			if t.children {
				fillSolid((t.a+t.b)/2-.03, (t.a+t.b)/2+.03, t.ro-6, t.ro-3, fade(c.accent, alpha))
			}
			if t.glow > 0 && t.ri < 170 {
				fillSolid(t.a+.07, t.b-.07, 164, 168, fade(c.accent, t.glow))
			}
		}
		// 中心盘
		fillSheen(64, c.hubIn, c.hubOut)
		{
			gpResetPath.Call(pth)
			gpAddEllipse.Call(pth, uintptr(math.Float32bits(fx(256-64))), uintptr(math.Float32bits(fx(256-64))),
				uintptr(math.Float32bits(fx(128))), uintptr(math.Float32bits(fx(128))))
			var pn uintptr
			hub := c.border
			if p.cancel {
				hub = c.warn
			}
			gpNewPen.Call(uintptr(hub), uintptr(math.Float32bits(1.5)), 0, uintptr(unsafe.Pointer(&pn)))
			gpDraw.Call(g, pn, pth)
			gpDelPen.Call(pn)
		}
		// 刻度钉
		for i := range p.items {
			tint := c.tick
			if i+1 == active {
				tint = c.accent
			}
			a := (float64(i) + 0.5) * step
			fillSolid(a-.025, a+.025, 58, 61, tint)
		}
		popGDI.NewProc("GdiFlush").Call()
	} else {
		// GDI+ 不可用：退回纯色填充（同老版观感）
		for _, t := range tiles {
			border, fill := ref(c.border), ref(c.petalIn)
			if t.on {
				border, fill = ref(c.accent), ref(c.activeIn)
			}
			bandPx(t.a+t.pad-.006, t.b-t.pad+.006, t.ri-1.4, t.ro+1.4, border)
			bandPx(t.a+t.pad+.006, t.b-t.pad-.006, t.ri, t.ro, fill)
		}
		discPx(64, ref(c.hubIn))
	}

	// ── GDI 文字与图标
	popGDI.NewProc("SetTextColor").Call(dc, ref(c.ink))
	popGDI.NewProc("SetBkMode").Call(dc, 1)
	text := func(pt wheelPoint, half float64, label []uint16) {
		if len(label) == 0 {
			return
		}
		box := popRect{pt.x - px(half), pt.y - px(12), pt.x + px(half), pt.y + px(12)}
		wheelText.Call(dc, uintptr(unsafe.Pointer(&label[0])), uintptr(len(label)), uintptr(unsafe.Pointer(&box)), 0x8825)
	}
	// textWith：先量宽——超出扇区预算就按比值缩字号（下限 10 设计像素），
	// 仍放不下由 DT_END_ELLIPSIS 截断，杜绝顶穿边缘。
	textWith := func(pt wheelPoint, half float64, label []uint16, base int32, back uintptr) {
		if len(label) == 0 {
			return
		}
		var sz struct{ x, y int32 }
		popGDI.NewProc("GetTextExtentPoint32W").Call(dc, uintptr(unsafe.Pointer(&label[0])), uintptr(len(label)), uintptr(unsafe.Pointer(&sz)))
		var tmp uintptr
		if budget := int32(px(half * 2)); sz.x > budget && sz.x > 0 {
			h := int32(float64(base) * float64(budget) / float64(sz.x))
			if h < 12 {
				h = 12
			}
			tmp = makeFont(h, 500, wheelFace)
			wheelSelect.Call(dc, tmp)
		}
		text(pt, half, label)
		if tmp != 0 {
			wheelSelect.Call(dc, back)
			popGDI.NewProc("DeleteObject").Call(tmp)
		}
	}
	for _, t := range tiles {
		if !t.ink {
			continue
		}
		pt := point((t.a+t.b)/2, (t.ri+t.ro)/2)
		child := t.ri > 170
		labelBase := int32(15)
		iconY, labelY, iconSize := -10.0, 12.0, 24.0
		if child {
			iconY, labelY, iconSize = -12, 14, 23
		}
		if t.icon != 0 {
			side := px(iconSize)
			popUser.NewProc("DrawIconEx").Call(dc, uintptr(pt.x-side/2), uintptr(pt.y+px(iconY)-side/2), t.icon, uintptr(side), uintptr(side), 0, 0, 3)
		} else {
			glyph := wheelGlyph(t.item)
			wheelSelect.Call(dc, symbol)
			popGDI.NewProc("SetTextColor").Call(dc, ref(c.accent))
			text(wheelPoint{pt.x, pt.y + px(iconY)}, 17, []uint16{glyph})
			wheelSelect.Call(dc, font)
			popGDI.NewProc("SetTextColor").Call(dc, ref(c.ink))
		}
		pt.y += px(labelY)
		half := min((t.ro-t.ri)/2+4, (t.ri+t.ro)/2*math.Sin(min((t.b-t.a)/2-t.pad, math.Pi/2))-3)
		if child {
			// 沿弦向（切向）扫描可用半宽：横向扫描在斜向扇区会算出零宽，
			// 长标签直接消失。极坐标下偏移 w 对应角增量 atan2(w, rt)。
			m := (t.a + t.b) / 2
			rt := (t.ri+t.ro)/2 + labelY
			room := func(dir float64) float64 {
				for w := 60.0; w > 0; w-- {
					ang := m + dir*math.Atan2(w, rt)
					if math.Hypot(rt, w) > t.ro-6 || ang < t.a+t.pad+.05 || ang > t.b-t.pad-.05 {
						continue
					}
					return w
				}
				return 0
			}
			left, right := room(-1), room(1)
			pt.x += px((right - left) / 2)
			half = (left + right) / 2
		}
		textWith(pt, half, t.label, labelBase, font)
	}
	label := []uint16{0x5FEB, 0x6377, 0x8F6E, 0x76D8} // 快捷轮盘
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
	textWith(point(0, 11), 54, label, 18, title)
	wheelSelect.Call(dc, caption)
	ink := c.accent
	if p.cancel {
		ink = c.warn
	}
	popGDI.NewProc("SetTextColor").Call(dc, ref(ink))
	textWith(point(math.Pi, 15), 50, hint, 14, caption)
}
