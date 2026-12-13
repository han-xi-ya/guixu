//go:build windows

package quickwheel

import (
	"math"
	"syscall"
	"unsafe"
)

// Software rasterizer for the wheel. Everything is computed analytically from
// distance functions (smoothstep edges), so the frame is anti-aliased at the
// native pixel size without supersampling; the output is premultiplied BGRA,
// which UpdateLayeredWindow consumes directly for per-pixel alpha.
//
// Geometry lives in a 512-unit design space centred at (256, 256); every
// radius/offset below is in those units and scaled by size/512 at render time.

// wrgb is a straight (non-premultiplied) 8-bit RGB colour.
type wrgb struct{ r, g, b uint8 }

func rgb(h uint32) wrgb { return wrgb{uint8(h >> 16), uint8(h >> 8), uint8(h)} }

// wheelPaint carries the whole wheel palette. The hex values mirror the
// 归墟 accent tokens in internal/ui/appearance.go (the platform layer must not
// import ui); the token name is cited next to each family.
type wheelPaint struct {
	discIn, discOut                wrgb // base plate radial gradient (cool paper / deep slate)
	groove                         wrgb // recessed bed the petals sit in
	bed                            wrgb // child-ring bed
	edge                           wrgb // rim stroke rings
	gap                            wrgb // cool gap between rings
	petalIn, petalOut              wrgb
	actIn, actMid, actOut          wrgb // active petal radial gradient
	ink, actInk                    wrgb // label ink on petal / on active petal
	glyph, actGlyph                wrgb // pictogram tint
	accent                         wrgb // hint text, halo, ticks of the active sector
	tick                           wrgb
	hubIn, hubOut, hubRing, hubInk wrgb
	shadow                         wrgb
	shadowA, hubShadowA            uint8
}

var (
	// Day: teal accent, light ramp (tokens: teal.light.primary/page/panel/
	// selected/border/text/mutedText).
	dayWheel = wheelPaint{
		discIn: rgb(0xfcfdfe), discOut: rgb(0xe9f0f2), groove: rgb(0xcbdbe1),
		bed: rgb(0xcfdfe4), edge: rgb(0xb7cad1), gap: rgb(0x9db8c1),
		petalIn: rgb(0xfdfefe), petalOut: rgb(0xeef4f6),
		actIn: rgb(0x0a6a70), actMid: rgb(0x0d8284), actOut: rgb(0x35ada6),
		ink: rgb(0x14252c), actInk: rgb(0xf2fbfa),
		glyph: rgb(0x0d8284), actGlyph: rgb(0xf4fdfc),
		accent: rgb(0x0d8284), tick: rgb(0xa9bcc3),
		hubIn: rgb(0xffffff), hubOut: rgb(0xf1f7f8), hubRing: rgb(0xc7d6d9), hubInk: rgb(0x14252c),
		shadow: rgb(0x3d5157), shadowA: 88, hubShadowA: 62,
	}
	// Night: deep slate plate, warm gold active petal (tokens:
	// teal.dark.page/panel/soft/selected/border/text/mutedText;
	// amber.dark.primary for the gold ramp).
	nightWheel = wheelPaint{
		discIn: rgb(0x16262e), discOut: rgb(0x0c1b22), groove: rgb(0x071318),
		bed: rgb(0x101e26), edge: rgb(0x31505a), gap: rgb(0x052326),
		petalIn: rgb(0x203239), petalOut: rgb(0x12252c),
		actIn: rgb(0x7d5518), actMid: rgb(0xc98a3a), actOut: rgb(0xf0b35c),
		ink: rgb(0xc6d6da), actInk: rgb(0x21160a),
		glyph: rgb(0x8ba1aa), actGlyph: rgb(0x2b1c05),
		accent: rgb(0xf0b35c), tick: rgb(0x3d5c68),
		hubIn: rgb(0x1b262c), hubOut: rgb(0x131c22), hubRing: rgb(0xc89a55), hubInk: rgb(0xe8f2f3),
		shadow: rgb(0x000000), shadowA: 160, hubShadowA: 128,
	}
	// Cancel keeps the wheel geometry but turns the whole disc red-toned
	// (tokens: cinnabar.light/night primary family).
	cancelDayWheel = wheelPaint{
		discIn: rgb(0xfdfafa), discOut: rgb(0xf6ebea), groove: rgb(0xe9d6d7),
		bed: rgb(0xf0e0e0), edge: rgb(0xd9bfc1), gap: rgb(0xc69ba0),
		petalIn: rgb(0xfdf9f9), petalOut: rgb(0xf6ebeb),
		actIn: rgb(0x8c1e30), actMid: rgb(0xa62a3c), actOut: rgb(0xcf5b66),
		ink: rgb(0x3c2226), actInk: rgb(0xfff5f5),
		glyph: rgb(0xa62a3c), actGlyph: rgb(0xfff0f0),
		accent: rgb(0xa62a3c), tick: rgb(0xbfa2a5),
		hubIn: rgb(0xfffdfd), hubOut: rgb(0xf9efef), hubRing: rgb(0xe4c8cb), hubInk: rgb(0x3c2226),
		shadow: rgb(0x54333a), shadowA: 90, hubShadowA: 74,
	}
	cancelNightWheel = wheelPaint{
		discIn: rgb(0x1c1214), discOut: rgb(0x120c0e), groove: rgb(0x0d0809),
		bed: rgb(0x160e10), edge: rgb(0x5c3a40), gap: rgb(0x2a1418),
		petalIn: rgb(0x291a1d), petalOut: rgb(0x1d1214),
		actIn: rgb(0x8a2b36), actMid: rgb(0xb14b55), actOut: rgb(0xff8b93),
		ink: rgb(0xe6d2d4), actInk: rgb(0x2b0d10),
		glyph: rgb(0xc99ba0), actGlyph: rgb(0xffe9ea),
		accent: rgb(0xff8b93), tick: rgb(0x6e4a4f),
		hubIn: rgb(0x22181a), hubOut: rgb(0x181012), hubRing: rgb(0xd66974), hubInk: rgb(0xf6ecea),
		shadow: rgb(0x000000), shadowA: 165, hubShadowA: 130,
	}
)

func paletteFor(p *popup) *wheelPaint {
	switch {
	case p.cancel && p.dark:
		return &cancelNightWheel
	case p.cancel:
		return &cancelDayWheel
	case p.dark:
		return &nightWheel
	default:
		return &dayWheel
	}
}

// Geometry, design units (512 space). The hit test in popup_windows.go uses
// the same language: petal band 78..159/165, child band 177..235/240, cancel
// beyond 244.
const (
	hubR     = 64.0 // hub disc
	hubRingW = 2.3  // hub ring stroke thickness
	hubShIn  = 63.0 // hub drop shadow falloff
	hubShOut = 78.0
	plateIn  = 71.5 // recessed bed under the main petals
	plateOut = 168.4
	petalRI  = 78.0
	petalRO  = 159.0
	petalRA  = 165.0 // active petal outer edge (微外扩 +6)
	rimIn    = 168.6
	rimOut   = 171.8
	discR    = 172.0 // closed silhouette radius
	gapIn    = 171.6 // 2px cool gap before the child bed
	gapOut   = 174.4
	childRI  = 177.0
	childRO  = 235.0
	childRA  = 240.0
	rim2In   = 242.0
	rim2Out  = 245.0
	childR   = 246.0 // open silhouette radius
	shadowW  = 13.0  // outer soft shadow width
	padMain  = 0.024 // petal seam half-angle, main ring
	padChild = 0.016 // petal seam half-angle, child ring
)

var (
	wheelSelect   = popGDI.NewProc("SelectObject")
	wheelCreate   = popGDI.NewProc("CreateFontW")
	wheelDelete   = popGDI.NewProc("DeleteObject")
	wheelText     = popUser.NewProc("DrawTextW")
	wheelIcon     = popUser.NewProc("DrawIconEx")
	wheelFace, _  = syscall.UTF16PtrFromString("Microsoft YaHei UI")
	symbolFace, _ = syscall.UTF16PtrFromString("Segoe MDL2 Assets")
)

// smoothstep of x across [a, b], clamped to 0..1.
func sstep(a, b, x float64) float64 {
	t := (x - a) / (b - a)
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return t * t * (3 - 2*t)
}

// band is 1 inside [a, b] with anti-aliased shoulders of width w.
func band(x, a, b, w float64) float64 {
	return sstep(a-w, a+w, x) * (1 - sstep(b-w, b+w, x))
}

func mixC(a, b wrgb, t float64) (float64, float64, float64) {
	return float64(a.r) + (float64(b.r)-float64(a.r))*t,
		float64(a.g) + (float64(b.g)-float64(a.g))*t,
		float64(a.b) + (float64(b.b)-float64(a.b))*t
}

// overC composites a straight colour with coverage cov over an opaque base.
func overC(rr, gg, bb, cov float64, col wrgb) (float64, float64, float64) {
	if cov <= 0 {
		return rr, gg, bb
	}
	if cov > 1 {
		cov = 1
	}
	return rr + (float64(col.r)-rr)*cov, gg + (float64(col.g)-gg)*cov, bb + (float64(col.b)-bb)*cov
}

// sec is one rasterised petal: padded boundary rays as unit vectors, scaled
// radii, a pixel bounding box, and the fill recipe.
type sec struct {
	x0, y0, x1, y1         int32
	ux0, uy0, ux1, uy1     float64 // boundary rays; zero vectors when full
	mux, muy               float64 // centre ray, for the group mark
	ri, ro                 float64
	halo                   float64 // >0 when active: outer glow band width
	dh                     float64 // padded half angular span, radians
	act, full, kids, child bool
	label                  []uint16
	icon                   uintptr
	logo                   *Bitmap
	it                     Item
}

// wrapPI folds an angle difference into [-pi, pi).
func wrapPI(x float64) float64 {
	for x >= math.Pi {
		x -= 2 * math.Pi
	}
	for x < -math.Pi {
		x += 2 * math.Pi
	}
	return x
}

// renderWheel paints one frame into a premultiplied BGRA buffer of size².
func renderWheel(p *popup, size int) []uint32 {
	c := paletteFor(p)
	s := float64(size) / 512
	ctr := float64(size) / 2
	pix := make([]uint32, size*size)

	open := p.open > 0 && p.open <= len(p.items) && len(p.items[p.open-1].Children) > 0
	active := p.hover
	if active == 0 {
		active = p.open
	}
	sil := discR * s
	if open {
		sil = childR * s
	}
	sil2 := sil * sil
	shMax := sil + shadowW*s
	shMax2 := shMax * shMax
	aa := 0.9 * s // edge anti-alias half-width

	step := 2 * math.Pi / float64(len(p.items))
	secs := make([]sec, 0, 8)
	for i, item := range p.items {
		on := i+1 == active
		secs = append(secs, p.makeSec(i, (float64(i)+0.5)*step, step, on, s, ctr, item, p.labels[i], p.icons[i]))
	}
	var csecs []sec
	if open {
		i := p.open - 1
		n := len(p.items[i].Children)
		for j, child := range p.items[i].Children {
			a0, a1 := capAngles(i, n, j, len(p.items))
			on := j+1 == p.childHover
			csecs = append(csecs, p.makeCapSec(a0, a1, on, s, ctr, child, p.childLabels[i][j], p.childIcons[i][j]))
		}
	}
	var petalR2, childR2 [2]float64
	petalR2 = [2]float64{(petalRI*s - aa) * (petalRI*s - aa), (petalRA*s + aa) * (petalRA*s + aa)}
	childR2 = [2]float64{(childRI*s - aa) * (childRI*s - aa), (childRA*s + aa) * (childRA*s + aa)}
	childLo, childHi := childR2[0], childR2[1]
	if !open {
		childHi = -1
	}
	hubShOut2 := hubShOut * s * hubShOut * s
	hubR2 := hubR * s * hubR * s
	tickR2 := [2]float64{(hubR - 8.5) * s * (hubR - 8.5) * s, (hubR - 3.5) * s * (hubR - 3.5) * s}

	discGrad := [3]float64{float64(c.discIn.r), float64(c.discIn.g), float64(c.discIn.b)}
	discSpan := [3]float64{float64(c.discOut.r) - discGrad[0], float64(c.discOut.g) - discGrad[1], float64(c.discOut.b) - discGrad[2]}

	for y := range size {
		dy := float64(y) + 0.5 - ctr
		row := y * size
		for x := range size {
			dx := float64(x) + 0.5 - ctr
			r2 := dx*dx + dy*dy
			if r2 > shMax2 {
				continue
			}
			i := row + x
			if r2 > sil2 {
				// Outer soft shadow over the transparent margin.
				t := (math.Sqrt(r2) - sil) / (shadowW * s)
				a := float64(c.shadowA) * (1 - t) * (1 - t) * (1 - t)
				if a <= 0.5 {
					continue
				}
				ai := uint32(a)
				if ai > 255 {
					ai = 255
				}
				pix[i] = ai<<24 | (uint32(c.shadow.r)*ai/255)<<16 | (uint32(c.shadow.g)*ai/255)<<8 | uint32(c.shadow.b)*ai/255
				continue
			}
			r := math.Sqrt(r2)

			// Base plate: cool paper gradient, then the recessed petal bed
			// and the rim stroke; open rings add a cool gap plus the child bed.
			tg := sstep(0, 1, r/(discR*s))
			rr, gg, bb := discGrad[0]+discSpan[0]*tg, discGrad[1]+discSpan[1]*tg, discGrad[2]+discSpan[2]*tg
			rr, gg, bb = overC(rr, gg, bb, band(r, plateIn*s, plateOut*s, 1.1*s), c.groove)
			rr, gg, bb = overC(rr, gg, bb, band(r, rimIn*s, rimOut*s, 0.9*s), c.edge)
			if open {
				rr, gg, bb = overC(rr, gg, bb, band(r, gapIn*s, gapOut*s, 0.9*s), c.gap)
				rr, gg, bb = overC(rr, gg, bb, band(r, gapOut*s, rim2In*s, 1.1*s), c.bed)
				rr, gg, bb = overC(rr, gg, bb, band(r, rim2In*s, rim2Out*s, 0.9*s), c.edge)
			}

			// Main petals: half-plane distances to the padded boundary rays
			// (the wedge span never exceeds pi, so the sign of the cross
			// product is an exact inside test and its magnitude, near the
			// seam, is the perpendicular distance).
			if r2 >= petalR2[0] && r2 <= petalR2[1] {
				for k := range secs {
					sp := &secs[k]
					if x < int(sp.x0) || x > int(sp.x1) || y < int(sp.y0) || y > int(sp.y1) {
						continue
					}
					cov := 1.0
					if !sp.full {
						e0 := dy*sp.ux0 - dx*sp.uy0
						e1 := dx*sp.uy1 - dy*sp.ux1
						if e0 < -aa || e1 < -aa {
							continue
						}
						cov = sstep(-aa, aa, e0) * sstep(-aa, aa, e1)
					}
					cov *= band(r, sp.ri, sp.ro, aa)
					if cov <= 0 {
						continue
					}
					tf := (r - sp.ri) / (sp.ro - sp.ri)
					if tf < 0 {
						tf = 0
					} else if tf > 1 {
						tf = 1
					}
					var col wrgb
					if sp.act {
						if tf < 0.5 {
							col = lerp(c.actIn, c.actMid, tf*2)
						} else {
							col = lerp(c.actMid, c.actOut, tf*2-1)
						}
					} else {
						col = lerp(c.petalIn, c.petalOut, tf)
					}
					rr, gg, bb = overC(rr, gg, bb, cov, col)
					if sp.halo > 0 {
						rr, gg, bb = overC(rr, gg, bb, cov*0.42*band(r, sp.ro, sp.ro+sp.halo, 1.1*s), c.accent)
					}
					if sp.kids {
						e := dx*sp.muy - dy*sp.mux
						if e < 0 {
							e = -e
						}
						mm := sstep(-aa, aa, 2.2*s-e)
						rr, gg, bb = overC(rr, gg, bb, mm*band(r, sp.ro-4.6*s, sp.ro-1.4*s, 0.8*s), c.accent)
					}
				}
			}
			// Child petals ride the same recipe on the outer bed.
			if open && r2 >= childLo && r2 <= childHi {
				for k := range csecs {
					sp := &csecs[k]
					if x < int(sp.x0) || x > int(sp.x1) || y < int(sp.y0) || y > int(sp.y1) {
						continue
					}
					e0 := dy*sp.ux0 - dx*sp.uy0
					e1 := dx*sp.uy1 - dy*sp.ux1
					if e0 < -aa || e1 < -aa {
						continue
					}
					cov := sstep(-aa, aa, e0) * sstep(-aa, aa, e1) * band(r, sp.ri, sp.ro, aa)
					if cov <= 0 {
						continue
					}
					tf := (r - sp.ri) / (sp.ro - sp.ri)
					if tf < 0 {
						tf = 0
					} else if tf > 1 {
						tf = 1
					}
					var col wrgb
					if sp.act {
						if tf < 0.5 {
							col = lerp(c.actIn, c.actMid, tf*2)
						} else {
							col = lerp(c.actMid, c.actOut, tf*2-1)
						}
					} else {
						col = lerp(c.petalIn, c.petalOut, tf)
					}
					rr, gg, bb = overC(rr, gg, bb, cov, col)
					if sp.halo > 0 {
						rr, gg, bb = overC(rr, gg, bb, cov*0.42*band(r, sp.ro, sp.ro+sp.halo, 1.1*s), c.accent)
					}
				}
			}

			// Hub: drop shadow, disc, ring; then the sector ticks.
			if r2 < hubShOut2 {
				sh := float64(c.hubShadowA) * (1 - sstep(hubR*s+1.5*s, hubShOut*s, r)) * sstep(hubShIn*s-2*s, hubShIn*s+1.5*s, r)
				rr, gg, bb = overC(rr, gg, bb, sh/255, c.gap)
			}
			if r2 <= hubR2 {
				th := sstep(0, 1, r/(hubR*s))
				rr, gg, bb = mixC(c.hubIn, c.hubOut, th)
				rr, gg, bb = overC(rr, gg, bb, band(r, (hubR-hubRingW)*s, hubR*s, 0.8*s), c.hubRing)
				if r2 >= tickR2[0] && r2 <= tickR2[1] {
					for k := range secs {
						sp := &secs[k]
						e := dx*sp.muy - dy*sp.mux
						if e < 0 {
							e = -e
						}
						if e < 1.1*s+aa {
							tint := c.tick
							if sp.act {
								tint = c.accent
							}
							rr, gg, bb = overC(rr, gg, bb, sstep(-aa, aa, 1.1*s+aa-e)*band(r, (hubR-7.5)*s, (hubR-4.5)*s, 0.6*s), tint)
						}
					}
				}
			}
			pix[i] = 0xff000000 | uint32(rr)&255<<16 | uint32(gg)&255<<8 | uint32(bb)&255
		}
	}

	rich := newRasterizer(c, pix, size, s, ctr)
	defer rich.close()
	for k := range secs {
		rich.deco(&secs[k])
	}
	for k := range csecs {
		rich.deco(&csecs[k])
	}
	rich.hubText(p)
	return pix
}

func lerp(a, b wrgb, t float64) wrgb {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	return wrgb{
		uint8(float64(a.r) + (float64(b.r)-float64(a.r))*t + 0.5),
		uint8(float64(a.g) + (float64(b.g)-float64(a.g))*t + 0.5),
		uint8(float64(a.b) + (float64(b.b)-float64(a.b))*t + 0.5),
	}
}

// makeSec builds one main-ring petal with its pixel bounds and rays.
func (p *popup) makeSec(i int, mid, step float64, on bool, s, ctr float64, item Item, label []uint16, icon uintptr) sec {
	ri, ro := petalRI, petalRO
	if on {
		ri, ro = petalRI-1, petalRA
	}
	sp := sec{ri: ri * s, ro: ro * s, act: on, kids: len(item.Children) > 0, label: label, it: item, icon: icon, logo: item.Logo}
	if on {
		sp.halo = 4.5 * s
	}
	half := step / 2
	if len(p.items) == 1 {
		sp.full = true
		sp.dh = math.Pi
	} else {
		if half > math.Pi/2 {
			half = math.Pi / 2
		}
		a0, a1 := mid-half+padMain, mid+half-padMain
		sn, cs := math.Sincos(a0)
		sp.ux0, sp.uy0 = sn, -cs
		sn, cs = math.Sincos(a1)
		sp.ux1, sp.uy1 = sn, -cs
		sp.dh = max(0, (a1-a0)/2)
	}
	sn, cs := math.Sincos(mid)
	sp.mux, sp.muy = sn, -cs
	sp.bbox(ctr, s)
	return sp
}

// makeCapSec builds one child-ring petal from a capAngles slice.
func (p *popup) makeCapSec(a0, a1 float64, on bool, s, ctr float64, item Item, label []uint16, icon uintptr) sec {
	ri, ro := childRI, childRO
	if on {
		ri, ro = childRI-0.5, childRA
	}
	sp := sec{ri: ri * s, ro: ro * s, act: on, child: true, label: label, it: item, icon: icon, logo: item.Logo}
	if on {
		sp.halo = 4.5 * s
	}
	s0, s1 := a0+padChild, a1-padChild
	if s1 <= s0 {
		s0, s1 = a0, a1
	}
	sn, cs := math.Sincos(s0)
	sp.ux0, sp.uy0 = sn, -cs
	sn, cs = math.Sincos(s1)
	sp.ux1, sp.uy1 = sn, -cs
	sp.dh = max(0, (s1-s0)/2)
	mid := (a0 + a1) / 2
	sn, cs = math.Sincos(mid)
	sp.mux, sp.muy = sn, -cs
	sp.bbox(ctr, s)
	return sp
}

// bbox limits the per-petal scan to the wedge rectangle (outer arc sampled at
// three angles so wide wedges stay inside).
func (sp *sec) bbox(ctr, s float64) {
	m := 3 * s
	var x0, y0, x1, y1 float64 = 1e9, 1e9, -1e9, -1e9
	var a0, a1 float64
	if sp.full {
		x0, y0 = -sp.ro, -sp.ro
		x1, y1 = sp.ro, sp.ro
	} else {
		a0 = math.Atan2(sp.ux0, -sp.uy0)
		a1 = math.Atan2(sp.ux1, -sp.uy1)
		if a1 < a0 {
			a1 += 2 * math.Pi
		}
	}
	if !sp.full {
		for _, pt := range [...]struct{ a, r float64 }{
			{a0, sp.ri}, {a1, sp.ri}, {a0, sp.ro}, {a1, sp.ro}, {(a0 + a1) / 2, sp.ro},
		} {
			sn, cs := math.Sincos(pt.a)
			px, py := pt.r*sn, -pt.r*cs
			x0 = min(x0, px)
			x1 = max(x1, px)
			y0 = min(y0, py)
			y1 = max(y1, py)
		}
	}
	sp.x0 = int32(max(0, math.Floor(ctr+x0-m)))
	sp.y0 = int32(max(0, math.Floor(ctr+y0-m)))
	sp.x1 = int32(min(2*ctr-1, math.Ceil(ctr+x1+m)))
	sp.y1 = int32(min(2*ctr-1, math.Ceil(ctr+y1+m)))
}

// rasterizer composites the content layers (labels, glyphs, icons, logo
// artwork, hub captions) onto the geometry buffer. Text goes through a GDI
// white-on-black luminance mask so the stock font rasteriser supplies the
// anti-aliasing; icons are read back with a black/white two-pass draw that
// recovers a premultiplied tile; embedded logo bitmaps are already
// premultiplied BGRA and mix directly.
type rasterizer struct {
	c     *wheelPaint
	pix   []uint32
	n     int
	s     float64
	ctr   float64
	mem   uintptr
	fonts [6]uintptr
	procD []uintptr
	ok    bool
}

func newRasterizer(c *wheelPaint, pix []uint32, n int, s, ctr float64) *rasterizer {
	r := &rasterizer{c: c, pix: pix, n: n, s: s, ctr: ctr}
	r.mem, _, _ = popGDI.NewProc("CreateCompatibleDC").Call(0)
	if r.mem == 0 {
		return r
	}
	mk := func(height float64, weight uintptr, face *uint16) uintptr {
		h, _, _ := wheelCreate.Call(uintptr(-int32(math.Round(height*s))), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(face)))
		return h
	}
	r.fonts = [6]uintptr{
		mk(13, 500, wheelFace),   // petal label
		mk(21, 400, symbolFace),  // petal pictogram
		mk(17, 600, wheelFace),   // hub title
		mk(11.5, 500, wheelFace), // hub hint
		mk(12, 500, wheelFace),   // child label
		mk(19, 400, symbolFace),  // child pictogram
	}
	for _, f := range r.fonts {
		if f == 0 {
			return r
		}
	}
	r.ok = true
	return r
}

func (r *rasterizer) close() {
	for _, f := range r.fonts {
		if f != 0 {
			wheelDelete.Call(f)
		}
	}
	if r.mem != 0 {
		popGDI.NewProc("DeleteDC").Call(r.mem)
	}
}

type textExtent struct{ x, y int32 }

// textMask rasterises a white label on a black DIB and returns the per-pixel
// coverage. maxW clamps the box so DrawText can ellipsify long labels.
func (r *rasterizer) textMask(font uintptr, label []uint16, maxW int) ([]uint8, int, int) {
	if !r.ok || len(label) == 0 {
		return nil, 0, 0
	}
	prev, _, _ := wheelSelect.Call(r.mem, font)
	var ext textExtent
	popGDI.NewProc("GetTextExtentPoint32W").Call(r.mem, uintptr(unsafe.Pointer(&label[0])), uintptr(len(label)), uintptr(unsafe.Pointer(&ext)))
	w := min(int(ext.x)+6, maxW)
	h := int(ext.y) + 4
	if w < 4 || h < 4 {
		wheelSelect.Call(r.mem, prev)
		return nil, 0, 0
	}
	info := bitmapInfo(w)
	info.height = -int32(h)
	var bits *uint32
	bmp, _, _ := popGDI.NewProc("CreateDIBSection").Call(r.mem, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 {
		wheelSelect.Call(r.mem, prev)
		return nil, 0, 0
	}
	old, _, _ := wheelSelect.Call(r.mem, bmp)
	popGDI.NewProc("SetTextColor").Call(r.mem, 0x00ffffff)
	popGDI.NewProc("SetBkMode").Call(r.mem, 1)
	rc := popRect{0, 0, int32(w), int32(h)}
	// DT_CENTER|DT_VCENTER|DT_SINGLELINE|DT_NOPREFIX|DT_END_ELLIPSIS|DT_NOCLIP
	wheelText.Call(r.mem, uintptr(unsafe.Pointer(&label[0])), uintptr(len(label)), uintptr(unsafe.Pointer(&rc)), 0x8925)
	popGDI.NewProc("GdiFlush").Call()
	src := unsafe.Slice(bits, w*h)
	cov := make([]uint8, w*h)
	for i, v := range src {
		a := byte(v)
		if g := byte(v >> 8); g > a {
			a = g
		}
		if b := byte(v >> 16); b > a {
			a = b
		}
		cov[i] = a
	}
	wheelSelect.Call(r.mem, old)
	wheelDelete.Call(bmp)
	wheelSelect.Call(r.mem, prev)
	return cov, w, h
}

// blitMask centres a coverage mask at (cx, cy) using col as the ink.
func (r *rasterizer) blitMask(cx, cy int, cov []uint8, w, h int, col wrgb) {
	x0, y0 := cx-w/2, cy-h/2
	for j := 0; j < h; j++ {
		y := y0 + j
		if y < 0 || y >= r.n {
			continue
		}
		for x := 0; x < w; x++ {
			px := x0 + x
			if px < 0 || px >= r.n {
				continue
			}
			a := uint32(cov[j*w+x])
			if a == 0 {
				continue
			}
			i := y*r.n + px
			cur := r.pix[i]
			inv := 255 - a
			nb := (uint32(col.b)*a + (cur&0xff)*inv + 127) / 255
			ng := (uint32(col.g)*a + ((cur>>8)&0xff)*inv + 127) / 255
			nr := (uint32(col.r)*a + ((cur>>16)&0xff)*inv + 127) / 255
			r.pix[i] = 0xff000000 | nr<<16 | ng<<8 | nb
		}
	}
}

// blitPremult centres a premultiplied BGRA tile; the canvas interior is
// opaque, so one over-composite per channel suffices.
func (r *rasterizer) blitPremult(cx, cy int, tile []uint32, side int) {
	x0, y0 := cx-side/2, cy-side/2
	for j := 0; j < side; j++ {
		y := y0 + j
		if y < 0 || y >= r.n {
			continue
		}
		for x := 0; x < side; x++ {
			px := x0 + x
			if px < 0 || px >= r.n {
				continue
			}
			v := tile[j*side+x]
			a := v >> 24
			if a == 0 {
				continue
			}
			i := y*r.n + px
			cur := r.pix[i]
			inv := 255 - a
			nb := min(255, (v&0xff)+((cur&0xff)*inv)>>8)
			ng := min(255, ((v>>8)&0xff)+(((cur>>8)&0xff)*inv)>>8)
			nr := min(255, ((v>>16)&0xff)+(((cur>>16)&0xff)*inv)>>8)
			r.pix[i] = 0xff000000 | nr<<16 | ng<<8 | nb
		}
	}
}

// iconTile reads a 32-bit icon back into a premultiplied BGRA tile. Drawing
// the icon over black yields the premultiplied colour; drawing over white
// additionally exposes the coverage via (white - black) per channel.
func (r *rasterizer) iconTile(icon uintptr, side int) ([]uint32, bool) {
	if !r.ok || icon == 0 || side < 2 {
		return nil, false
	}
	var pass [2][]uint32
	for k := range pass {
		info := bitmapInfo(side)
		var bits *uint32
		bmp, _, _ := popGDI.NewProc("CreateDIBSection").Call(r.mem, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
		if bmp == 0 {
			return nil, false
		}
		prev, _, _ := wheelSelect.Call(r.mem, bmp)
		if k == 1 {
			popGDI.NewProc("PatBlt").Call(r.mem, 0, 0, uintptr(side), uintptr(side), 0x00ffffff) // WHITENESS
		}
		wheelIcon.Call(r.mem, 0, 0, icon, uintptr(side), uintptr(side), 0, 0, 3) // DI_NORMAL
		popGDI.NewProc("GdiFlush").Call()
		pass[k] = unsafe.Slice(bits, side*side)
		out := make([]uint32, side*side)
		copy(out, pass[k])
		pass[k] = out
		wheelSelect.Call(r.mem, prev)
		wheelDelete.Call(bmp)
	}
	tile := make([]uint32, side*side)
	for i := range tile {
		b, w := pass[0][i], pass[1][i]
		// (white - black) per channel measures the transparent remainder;
		// its inverse is the coverage, and the black render is already the
		// premultiplied colour.
		da := max(max(uint32(w>>16)-uint32(b>>16), uint32((w>>8)&0xff)-uint32((b>>8)&0xff)), uint32(w&0xff)-uint32(b&0xff))
		a := uint32(255) - da
		if a > 255 {
			a = 255
		}
		if a == 0 {
			continue
		}
		nb := min(b&0xff, a)
		ng := min((b>>8)&0xff, a)
		nr := min((b>>16)&0xff, a)
		tile[i] = a<<24 | nr<<16 | ng<<8 | nb
	}
	return tile, true
}

// blitLogo box-averages embedded premultiplied BGRA artwork down to side and
// composites it directly (no icon round trip).
func (r *rasterizer) blitLogo(b *Bitmap, cx, cy, side int) {
	if b == nil || side < 2 || b.Side < 2 || b.Stride < b.Side*4 || len(b.Pix) < b.Stride*(b.Side-1)+b.Side*4 {
		return
	}
	tile := make([]uint32, side*side)
	for ty := range side {
		y0 := ty * b.Side / side
		y1 := max(y0+1, (ty+1)*b.Side/side)
		for tx := range side {
			x0 := tx * b.Side / side
			x1 := max(x0+1, (tx+1)*b.Side/side)
			var sumB, sumG, sumR, sumA, cnt uint32
			for sy := y0; sy < y1; sy++ {
				row := b.Pix[sy*b.Stride:]
				for sx := x0; sx < x1; sx++ {
					o := sx * 4
					a := uint32(row[o+3])
					sumB += uint32(row[o])
					sumG += uint32(row[o+1])
					sumR += uint32(row[o+2])
					sumA += a
					cnt++
				}
			}
			a := sumA / cnt
			tile[ty*side+tx] = a<<24 | (sumR/cnt&0xff)<<16 | (sumG/cnt&0xff)<<8 | sumB/cnt&0xff
		}
	}
	r.blitPremult(cx, cy, tile, side)
}

// deco paints the pictogram/icon/logo and the label of one petal.
func (r *rasterizer) deco(sp *sec) {
	if sp.ri <= 0 {
		return
	}
	midR := (sp.ri + sp.ro) / 2
	cx := int(math.Round(r.ctr + midR*sp.mux))
	cy := int(math.Round(r.ctr + midR*sp.muy))
	iconY, labelY, iconSide, labelFont, symbolFont := -10.0, 12.0, 25, r.fonts[0], r.fonts[1]
	if sp.child {
		iconY, labelY, iconSide, labelFont, symbolFont = -11.0, 13.0, 22, r.fonts[4], r.fonts[5]
	}
	icx, icy := cx, cy+int(math.Round(iconY*r.s))
	ink, tint := r.c.ink, r.c.glyph
	if sp.act {
		ink, tint = r.c.actInk, r.c.actGlyph
	}
	switch {
	case sp.icon != 0:
		if tile, ok := r.iconTile(sp.icon, iconSide); ok {
			r.blitPremult(icx, icy, tile, iconSide)
		}
	case sp.logo != nil:
		r.blitLogo(sp.logo, icx, icy, iconSide)
	default:
		cov, w, h := r.textMask(symbolFont, []uint16{wheelGlyph(sp.it)}, iconSide*3)
		if cov != nil {
			r.blitMask(icx, icy, cov, w, h, tint)
		}
	}
	if len(sp.label) == 0 {
		return
	}
	half := min((sp.ro-sp.ri)/2+4*r.s, midR*math.Sin(min(sp.dh, math.Pi/2))-3*r.s)
	if sp.child {
		half = r.childFit(sp, 14*r.s)
	}
	cov, w, h := r.textMask(labelFont, sp.label, max(8, 2*int(half)))
	if cov != nil {
		r.blitMask(cx, cy+int(math.Round(labelY*r.s)), cov, w, h, ink)
	}
}

// childFit searches the widest horizontal text box that stays inside the
// curved child face, mirroring the old tessellated renderer's room() probe.
func (r *rasterizer) childFit(sp *sec, labelH float64) float64 {
	midR := (sp.ri + sp.ro) / 2
	x, y := midR*sp.mux, midR*sp.muy+13*r.s
	a0 := math.Atan2(sp.ux0, -sp.uy0)
	a1 := math.Atan2(sp.ux1, -sp.uy1)
	if a1 < a0 {
		a1 += 2 * math.Pi
	}
	c0s, c0c := math.Sincos(a0)
	c1s, c1c := math.Sincos(a1)
	near, far := max(0.0, math.Abs(y)-labelH/2), math.Abs(y)+labelH/2
	inner, outer := sp.ri+3*r.s, sp.ro-4.5*r.s
	room := func(dir float64) float64 {
		for wd := 45.0 * r.s; wd > 0; wd-- {
			u := x + dir*wd
			// Signed distance from the ink point to each seam line through
			// the wheel centre: seam normals are (cos a, sin a), the main
			// ring lies right of its start line and left of its end line.
			g0 := u*c0c + y*c0s
			g1 := u*c1c + y*c1s
			if u*u+near*near >= inner*inner && u*u+far*far <= outer*outer &&
				g0-labelH/2*math.Abs(c0s) >= 3*r.s && -g1-labelH/2*math.Abs(c1s) >= 3*r.s {
				return wd
			}
		}
		return 0
	}
	left, right := room(-1), room(1)
	return max(10, (left+right)/2)
}

func (r *rasterizer) hubText(p *popup) {
	if !r.ok {
		return
	}
	label := []uint16{'快', '捷', '轮', '盘'}
	hint := []uint16{'移', '向', '条', '目', '选', '择'}
	actionHint := func(item Item) []uint16 {
		if item.Run == nil {
			return []uint16{'预', '览', '不', '执', '行'}
		}
		return []uint16{'点', '击', '启', '动'}
	}
	active := p.hover
	if active == 0 {
		active = p.open
	}
	open := p.open > 0 && p.open <= len(p.items) && len(p.items[p.open-1].Children) > 0
	switch {
	case p.cancel:
		label = []uint16{'取', '消'}
		hint = []uint16{'点', '击', '关', '闭'}
	case open && p.childHover > 0:
		label = p.childLabels[p.open-1][p.childHover-1]
		hint = actionHint(p.items[p.open-1].Children[p.childHover-1])
	case active > 0:
		label = p.labels[active-1]
		hint = actionHint(p.items[active-1])
		if len(p.items[active-1].Children) != 0 {
			hint = []uint16{'移', '向', '子', '项'}
		}
	}
	if cov, w, h := r.textMask(r.fonts[2], label, int(120*r.s)); cov != nil {
		r.blitMask(int(r.ctr), int(math.Round(r.ctr-13*r.s)), cov, w, h, r.c.hubInk)
	}
	if cov, w, h := r.textMask(r.fonts[3], hint, int(120*r.s)); cov != nil {
		r.blitMask(int(r.ctr), int(math.Round(r.ctr+12*r.s)), cov, w, h, r.c.accent)
	}
}
