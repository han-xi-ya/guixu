//go:build windows

package main

import (
	"math"

	"github.com/vivaui/viva/gfx"
)

// 测速盘（对齐 m.speedtest.cn 跑动态）：近全环（底部缺口 60°）、粗渐变带
// （青→蓝→紫）、弧端圆帽、白圆点指示进度、环内数字刻度（视图叠加文字）。
// viewBox 200×200：中心 (100,100)，外圈半径 88，环带宽 16。
// 刻度分段等距：锚点 0/5/10/25/50/100/150/300/500/1000 沿 300° 弧均分，
// 段中再点小刻度——常用宽带区间不再被对数挤在角落。

const (
	gaugeCx, gaugeCy = 100.0, 100.0
	gaugeR           = 88.0
	gaugeBand        = 16.0
	gaugeStartDeg    = 120.0 // y 向下：120°=左下，顺时针经顶部到 420°(=60°)右下
	gaugeSweepDeg    = 300.0
	gaugeArcStep     = 2.0
)

// gaugeLabelVals 是环内数字刻度（Mbps，与参考站同口径；MB/s 作副读数显示，
// 不顶替主刻度）。常用档沿弧均分。
var gaugeLabelVals = []float64{0, 5, 10, 25, 50, 100, 150, 300, 500, 1000}

// gaugeMinorVals 是相邻数字刻度之间的段中点（小刻度点让盘面细起来）。
var gaugeMinorVals = []float64{2.5, 17.5, 37.5, 75, 125, 225, 400, 750, 900}

// 渐变三段（参考图：青→蓝→紫沿弧推进）。
var (
	gaugeSegTeal   = gfx.RGB24(0x14b8a6)
	gaugeSegBlue   = gfx.RGB24(0x3b82f6)
	gaugeSegPurple = gfx.RGB24(0x8b5cf6)
)

// gaugeFrac 把 Mbps 映到扫角比例 0..1：按 gaugeLabelVals 锚点分段线性、段间等距；
// NaN/负数归 0，1000 Mbps 封顶。
func gaugeFrac(mbps float64) float64 {
	if !(mbps > 0) {
		return 0
	}
	if mbps >= gaugeLabelVals[len(gaugeLabelVals)-1] {
		return 1
	}
	segs := float64(len(gaugeLabelVals) - 1)
	for i := range len(gaugeLabelVals) - 1 {
		lo, hi := gaugeLabelVals[i], gaugeLabelVals[i+1]
		if mbps <= hi {
			return (float64(i) + (mbps-lo)/(hi-lo)) / segs
		}
	}
	return 1
}

func gaugePoint(deg, radius float64) (float32, float32) {
	r := deg * math.Pi / 180
	return float32(gaugeCx + radius*math.Cos(r)), float32(gaugeCy + radius*math.Sin(r))
}

// gaugeAngle 返回某读数的环上角度（视图摆数字用）。
func gaugeAngle(mbps float64) float64 {
	return gaugeStartDeg + gaugeSweepDeg*gaugeFrac(mbps)
}

// gaugeArcBand 是一段环带多边形：外弧 a0→a1，内弧 a1→a0 回闭合。
func gaugeArcBand(a0, a1, rOuter, rInner float64) []gfx.PathCommand {
	if a1 < a0 {
		a1 = a0
	}
	var cmds []gfx.PathCommand
	x, y := gaugePoint(a0, rOuter)
	cmds = append(cmds, gfx.MoveTo(x, y))
	for a := a0 + gaugeArcStep; a <= a1+0.001; a += gaugeArcStep {
		x, y = gaugePoint(a, rOuter)
		cmds = append(cmds, gfx.LineTo(x, y))
	}
	x, y = gaugePoint(a1, rInner)
	cmds = append(cmds, gfx.LineTo(x, y))
	for a := a1 - gaugeArcStep; a >= a0-0.001; a -= gaugeArcStep {
		x, y = gaugePoint(a, rInner)
		cmds = append(cmds, gfx.LineTo(x, y))
	}
	return append(cmds, gfx.ClosePath())
}

// gaugeDot 是小圆点（弧端帽与进度指示用）。
func gaugeDot(cx, cy, r float64) []gfx.PathCommand {
	var cmds []gfx.PathCommand
	for i := range 20 {
		a := float64(i) * 18 * math.Pi / 180
		x, y := float32(cx+r*math.Cos(a)), float32(cy+r*math.Sin(a))
		if i == 0 {
			cmds = append(cmds, gfx.MoveTo(x, y))
		} else {
			cmds = append(cmds, gfx.LineTo(x, y))
		}
	}
	return append(cmds, gfx.ClosePath())
}

// gaugeIcon 造整枚环盘：底环（track）→ 段中小刻度点（tick）→ 三段渐变进度弧
// （每段两端圆帽收口）→ 弧端白点（带 track 色光晕垫底）。0 值时只剩底环和刻度点。
func gaugeIcon(mbps float64, track, tick, dot gfx.Color) gfx.Icon {
	frac := gaugeFrac(mbps)
	end := gaugeAngle(mbps)
	mid := gaugeR - gaugeBand/2
	icon := gfx.Icon{ViewBox: 200}
	icon.Layers = append(icon.Layers,
		gfx.IconLayer{Fill: track, Commands: gaugeArcBand(gaugeStartDeg, gaugeStartDeg+gaugeSweepDeg, gaugeR, gaugeR-gaugeBand)})
	for _, v := range gaugeMinorVals {
		x, y := gaugePoint(gaugeAngle(v), gaugeR-gaugeBand-13)
		icon.Layers = append(icon.Layers, gfx.IconLayer{Fill: tick, Commands: gaugeDot(float64(x), float64(y), 1.8)})
	}
	if frac > 0 {
		// 进度弧按整环三等分取色，截到当前角——颜色随速度推进，和参考图一致。
		bands := []struct {
			a0, a1 float64
			color  gfx.Color
		}{
			{gaugeStartDeg, gaugeStartDeg + gaugeSweepDeg/3, gaugeSegTeal},
			{gaugeStartDeg + gaugeSweepDeg/3, gaugeStartDeg + 2*gaugeSweepDeg/3, gaugeSegBlue},
			{gaugeStartDeg + 2*gaugeSweepDeg/3, gaugeStartDeg + gaugeSweepDeg, gaugeSegPurple},
		}
		for _, b := range bands {
			if end <= b.a0 {
				continue
			}
			a1 := math.Min(end, b.a1)
			icon.Layers = append(icon.Layers,
				gfx.IconLayer{Fill: b.color, Commands: gaugeArcBand(b.a0, a1, gaugeR, gaugeR-gaugeBand)})
			// 段接缝与起点垫同色圆帽，消掉多边形拼缝的锯齿台阶。
			for _, a := range []float64{b.a0, a1} {
				x, y := gaugePoint(a, mid)
				icon.Layers = append(icon.Layers, gfx.IconLayer{Fill: b.color, Commands: gaugeDot(float64(x), float64(y), gaugeBand/2)})
			}
		}
		// 进度白点：track 色光晕 + 白心，压在弧端。
		x, y := gaugePoint(end, mid)
		icon.Layers = append(icon.Layers,
			gfx.IconLayer{Fill: track, Commands: gaugeDot(float64(x), float64(y), 10)},
			gfx.IconLayer{Fill: dot, Commands: gaugeDot(float64(x), float64(y), 7.5)})
	}
	return icon
}

// speedCircleIcon 画一枚实心渐变圆（m.speedtest.cn 空闲态大圆钮：青→teal 斜向渐变）。
func speedCircleIcon(from, to gfx.Color) gfx.Icon {
	var cmds []gfx.PathCommand
	for i := range 36 {
		a := float64(i) * 10 * math.Pi / 180
		x, y := float32(100+100*math.Cos(a)), float32(100+100*math.Sin(a))
		if i == 0 {
			cmds = append(cmds, gfx.MoveTo(x, y))
		} else {
			cmds = append(cmds, gfx.LineTo(x, y))
		}
	}
	cmds = append(cmds, gfx.ClosePath())
	return gfx.Icon{ViewBox: 200, Layers: []gfx.IconLayer{{
		Fill:     from,
		Gradient: &gfx.LinearGradient{Start: gfx.Point{X: 0, Y: 0}, End: gfx.Point{X: 200, Y: 200}, From: from, To: to},
		Commands: cmds,
	}}}
}

// sparkIcon 把一串 Mbps 采样画成"网格 + 面积 + 折线 + 峰值点"曲线
// （viewBox 200×40，宽幅适合拉满右列；y 轴按序列最大值归一，至少按 10 归一
// 防"一条直线贴底"）。少于 2 点给空图标（不画假曲线）。
func sparkIcon(samples []float64, line, grid gfx.Color) gfx.Icon {
	icon := gfx.Icon{ViewBox: 200, ViewHeight: 40, Stroke: 2, Cap: gfx.CapRound, Join: gfx.JoinRound}
	if len(samples) < 2 {
		return icon
	}
	// 背景网格：三横三竖细矩形（填充层画不出线宽）。
	for _, y := range []float64{5, 21, 38} {
		icon.Layers = append(icon.Layers, gfx.IconLayer{Fill: grid, Commands: []gfx.PathCommand{
			gfx.MoveTo(0, float32(y)), gfx.LineTo(200, float32(y)), gfx.LineTo(200, float32(y+0.8)), gfx.MoveTo(0, float32(y+0.8)), gfx.ClosePath(),
		}})
	}
	for _, x := range []float64{50, 100, 150} {
		icon.Layers = append(icon.Layers, gfx.IconLayer{Fill: grid, Commands: []gfx.PathCommand{
			gfx.MoveTo(float32(x), 0), gfx.LineTo(float32(x+0.8), 0), gfx.LineTo(float32(x+0.8), 40), gfx.MoveTo(float32(x), 40), gfx.ClosePath(),
		}})
	}
	maxV := 10.0
	peakIdx := 0
	for i, v := range samples {
		if v > maxV {
			maxV = v
		}
		if v > samples[peakIdx] {
			peakIdx = i
		}
	}
	step := float64(196) / float64(len(samples)-1)
	type pt struct{ x, y float32 }
	pts := make([]pt, 0, len(samples))
	for i, v := range samples {
		pts = append(pts, pt{float32(2 + float64(i)*step), float32(38 - v/maxV*33)})
	}
	for i, p := range pts {
		if i == 0 {
			icon.Commands = append(icon.Commands, gfx.MoveTo(p.x, p.y))
		} else {
			icon.Commands = append(icon.Commands, gfx.LineTo(p.x, p.y))
		}
	}
	area := []gfx.PathCommand{gfx.MoveTo(pts[0].x, 39)}
	for _, p := range pts {
		area = append(area, gfx.LineTo(p.x, p.y))
	}
	area = append(area, gfx.LineTo(pts[len(pts)-1].x, 39), gfx.ClosePath())
	icon.Layers = append(icon.Layers, gfx.IconLayer{Fill: line.WithAlpha(0.14), Commands: area})
	// 峰值点：最大采样处一颗实心小圆（线色），一眼看出这条腿跑过哪里。
	icon.Layers = append(icon.Layers, gfx.IconLayer{Fill: line, Commands: gaugeDot(float64(pts[peakIdx].x), float64(pts[peakIdx].y), 3.4)})
	return icon
}
