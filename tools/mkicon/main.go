// mkicon 从几何参数直接画出 PNG 图标（不依赖 SVG 渲染器）。
// 归墟的 logo 是纯几何：圆角矩形底 + 三条水脉曲线 + 三层同心圆。
package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
)

var (
	deepTop = color.RGBA{11, 58, 74, 255}  // #0b3a4a
	deepBot = color.RGBA{6, 32, 40, 255}   // #062028
	mid     = color.RGBA{13, 90, 112, 255} // #0d5a70
	core    = color.RGBA{4, 34, 46, 255}   // #04222e
	white   = color.RGBA{255, 255, 255, 255}
)

func main() {
	out := os.Args[1]
	size := 256
	if len(os.Args) > 2 {
		fmt.Sscanf(os.Args[2], "%d", &size)
	}
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	if size <= 24 {
		drawIconSmall(img, size)
	} else {
		drawIcon(img, size)
	}
	f, err := os.Create(out)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		panic(err)
	}
	fmt.Println("已写出:", out, size, "x", size)
}

// drawIcon 画归墟 logo：百川汇流。
//
// 视觉要点（第三版，砍掉多余的"潭眼"）：
//  1. **不画任何圆形** —— 前两版都因为加了个圆而变成"发光的球"，
//     球心亮边暗像灯泡，边亮心暗像黑洞，都不对；
//  2. 归墟是"水流入一个开口" ⇒ 画**三条水脉向中央收束**，
//     收束处留一个**深色小口**（比底色略深，暗示深）；
//  3. 三条呈 120° 对称，整体重心在中央。
func drawIcon(img *image.RGBA, size int) {
	s := float64(size)
	scale := s / 256.0
	radius := 56 * scale

	// 底：圆角矩形 + 垂直渐变
	for y := 0; y < size; y++ {
		t := float64(y) / s
		col := mix(deepTop, deepBot, t)
		for x := 0; x < size; x++ {
			if !inRoundedRect(float64(x)+0.5, float64(y)+0.5, s, s, radius) {
				continue
			}
			img.Set(x, y, col)
		}
	}

	// 三条水脉：**绕中心 120° 等角分布，向心收束**
	//
	// 第三版教训：给水脉加了弧度就成了"三只爪子"，旋转感压过了汇聚感。
	// 归墟是**向心**的，不是旋转的 ⇒ 弧度只留一点点，整体近似直线内收。
	for i := 0; i < 3; i++ {
		ang := -math.Pi/2 + float64(i)*2*math.Pi/3 // 正上方起，每条 120°
		sx := 128 + 84*math.Cos(ang)
		sy := 128 + 84*math.Sin(ang)
		ex := 128 + 13*math.Cos(ang)
		ey := 128 + 13*math.Sin(ang)
		// 控制点在中段轻微外鼓，弧度约 1/10 —— 几乎笔直，但不死板
		mx := 128 + 54*math.Cos(ang)
		my := 128 + 54*math.Sin(ang)
		cx := mx + 9*math.Cos(ang+math.Pi/2)
		cy := my + 9*math.Sin(ang+math.Pi/2)
		drawTaperedRibbon(img, size, scale,
			sx, sy, ex, ey, cx, cy, mx, my, 22, 5, white)
	}

	// 收束口：一个**深色小点**，比底更深，暗示"流进去就没了"
	drawDisc(img, size, 128, 128, 15*scale, core)
	drawDisc(img, size, 128, 128, 8*scale, color.RGBA{2, 16, 22, 255})
}

// drawIconSmall 是 16px 专用的**极限简化版**。
//
// 教训（旧品牌规范原话）：「24px 以下务必换用对应的小尺寸版，
// 勿直接缩放主图」。实测：主图的水脉宽 22/256，缩到 16px 只剩 1.4 像素 ⇒ 完全糊掉。
//
// 第二版教训：即便画了简化版，用**抗锯齿曲线**画辐条在 16px 下仍是锯齿麻点。
// ⇒ 16px 版改成**整数像素的实心形状**：三条 2×5 的像素条 + 中心 2×2 深点，
//
//	全部落在整数网格上，零抗锯齿、零灰边。
func drawIconSmall(img *image.RGBA, size int) {
	// 底：圆角矩形
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if !smallRoundedRect(x, y, size) {
				continue
			}
			img.Set(x, y, deepBot)
		}
	}

	// 三条辐条与中心点：**按 16px 网格的比例铺到实际尺寸**。
	//
	// 第二版教训：坐标按 16px 手排后直接用到 24px 上，图形会偏小且偏左上。
	// ⇒ 这里用比例映射：u = 像素坐标 × size / 16，再取整。
	unit := float64(size) / 16.0
	put := func(ix, iy int, c color.Color) {
		x := int(float64(ix) * unit)
		y := int(float64(iy) * unit)
		w := int(math.Ceil(unit))
		for dy := 0; dy < w; dy++ {
			for dx := 0; dx < w; dx++ {
				px, py := x+dx, y+dy
				if px >= 0 && px < size && py >= 0 && py < size {
					img.Set(px, py, c)
				}
			}
		}
	}

	// 上：x=7..8  y=2..6
	for y := 2; y <= 6; y++ {
		put(7, y, white)
	}
	// 右下：x=9..10  y=9..13
	for y := 9; y <= 13; y++ {
		put(9, y, white)
	}
	// 左下：x=5..6  y=9..13
	for y := 9; y <= 13; y++ {
		put(5, y, white)
	}
	// 中心：2×2 深点
	for y := 7; y <= 8; y++ {
		for x := 7; x <= 8; x++ {
			put(x, y, core)
		}
	}
}

// smallRoundedRect 是 16px 下按整数像素近似的小圆角矩形。
func smallRoundedRect(x, y, size int) bool {
	// 角上 2×2 区域切掉对角的一个像素
	if (x < 2 || x >= size-2) && (y < 2 || y >= size-2) {
		cx := 0
		if x >= size-2 {
			cx = size - 1
		}
		cy := 0
		if y >= size-2 {
			cy = size - 1
		}
		dx := x - cx
		dy := y - cy
		if dx*dx+dy*dy > 1 {
			return false
		}
	}
	return true
}

func mix(a, b color.RGBA, t float64) color.RGBA {
	return color.RGBA{
		R: uint8(float64(a.R) + (float64(b.R)-float64(a.R))*t),
		G: uint8(float64(a.G) + (float64(b.G)-float64(a.G))*t),
		B: uint8(float64(a.B) + (float64(b.B)-float64(a.B))*t),
		A: 255,
	}
}

// drawTaperedRibbon 画一条**由粗到细**的二次贝塞尔曲线（圆头收尖）。
//
// 水脉"流进"潭里，不该是等宽的 —— 末端收细才像流进去。
func drawTaperedRibbon(img *image.RGBA, size int, scale float64,
	x0, y0, x1, y1, cx, cy, c2x, c2y, wStart, wEnd float64, col color.Color) {
	steps := 300
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		mt := 1 - t
		px := (mt*mt*x0 + 2*mt*t*cx + t*t*x1) * scale
		py := (mt*mt*y0 + 2*mt*t*cy + t*t*y1) * scale
		w := (wStart + (wEnd-wStart)*t) * scale / 2
		drawDisc(img, size, int(px), int(py), w, col)
	}
}

// drawDisc 画一个实心圆。
func drawDisc(img *image.RGBA, size int, cx, cy int, r float64, col color.Color) {
	r2 := r * r
	minX := int(float64(cx) - r - 1)
	maxX := int(float64(cx) + r + 1)
	minY := int(float64(cy) - r - 1)
	maxY := int(float64(cy) + r + 1)
	if minX < 0 {
		minX = 0
	}
	if minY < 0 {
		minY = 0
	}
	if maxX >= size {
		maxX = size - 1
	}
	if maxY >= size {
		maxY = size - 1
	}
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			dx := float64(x) + 0.5 - float64(cx)
			dy := float64(y) + 0.5 - float64(cy)
			if dx*dx+dy*dy <= r2 {
				img.Set(x, y, col)
			}
		}
	}
}

// inRoundedRect 判断点是否在圆角矩形内。
func inRoundedRect(x, y, w, h, r float64) bool {
	if x < 0 || y < 0 || x > w || y > h {
		return false
	}
	cx := math.Min(math.Max(x, r), w-r)
	cy := math.Min(math.Max(y, r), h-r)
	dx := x - cx
	dy := y - cy
	return dx*dx+dy*dy <= r*r
}
