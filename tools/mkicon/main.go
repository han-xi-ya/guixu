// mkicon 从几何参数直接画出归墟的图标（不依赖 SVG 渲染器）。
//
// 用法：
//
//	go run ./tools/mkicon assets/logo-256.png [size]   # 单张 PNG（默认 256）
//	go run ./tools/mkicon -ico assets/logo.ico          # 手写标准 ICO 容器（7 档 PNG 内嵌）
//
// 第四版「百川归峡」：五条水脉自上缘散开（三角洲汊流），向心收束汇入
// 中下方的**菱形峡口**（墟口）。重心上移，下方留深黑 = 墟之"深"。
package main

import (
	"bytes"
	"encoding/binary"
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
	mid     = color.RGBA{13, 90, 112, 255} // #0d5a70（备用高亮）
	core    = color.RGBA{4, 34, 46, 255}   // #04222e 峡口
	abyss   = color.RGBA{2, 16, 22, 255}   // #021016 峡口芯（最深）
	white   = color.RGBA{255, 255, 255, 255}
)

func main() {
	if len(os.Args) > 2 && os.Args[1] == "-ico" {
		if err := writeICO(os.Args[2]); err != nil {
			panic(err)
		}
		fmt.Println("已写出:", os.Args[2])
		return
	}
	out := os.Args[1]
	size := 256
	if len(os.Args) > 2 {
		fmt.Sscanf(os.Args[2], "%d", &size)
	}
	f, err := os.Create(out)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	if err := png.Encode(f, draw(size)); err != nil {
		panic(err)
	}
	fmt.Println("已写出:", out, size, "x", size)
}

// draw 按尺寸选图形版本：24px 以下走整数网格简化版，其余走主图。
func draw(size int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	if size <= 24 {
		drawIconSmall(img, size)
	} else {
		drawIcon(img, size)
	}
	return img
}

// pngBytes 把一张档位的图编成 PNG 字节（ICO 容器用）。
func pngBytes(size int) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, draw(size)); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// writeICO 手写标准 ICO 容器：6 字节头 + 16 字节目录项 ×N + PNG 数据顺序拼接。
// 256px 档的宽高字节写 0（ICO 约定表示 256）。
func writeICO(path string) error {
	sizes := []int{16, 24, 32, 48, 64, 128, 256}
	var blobs [][]byte
	for _, s := range sizes {
		blobs = append(blobs, pngBytes(s))
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := binary.Write(f, binary.LittleEndian, []uint16{0, 1, uint16(len(sizes))}); err != nil {
		return err
	}
	offset := uint32(6 + 16*len(sizes))
	for i, s := range sizes {
		var e [16]byte
		if s < 256 {
			e[0], e[1] = byte(s), byte(s)
		}
		binary.LittleEndian.PutUint16(e[2:], 1)  // planes
		binary.LittleEndian.PutUint16(e[4:], 32) // bpp
		binary.LittleEndian.PutUint32(e[8:], uint32(len(blobs[i])))
		binary.LittleEndian.PutUint32(e[12:], offset)
		if _, err := f.Write(e[:]); err != nil {
			return err
		}
		offset += uint32(len(blobs[i]))
	}
	for _, b := range blobs {
		if _, err := f.Write(b); err != nil {
			return err
		}
	}
	return nil
}

// drawIcon 画归墟 logo 主图：百川归峡。
//
// 视觉要点（第四版）：
//  1. **不画任何圆形**（第二版教训：圆 = 发光的球，灯泡/黑洞都不对）；
//     墟口是**菱形**——四角分明，是"裂开的口"；
//  2. 五条水脉从**上缘散开**，全部向中下方的峡口收束 ——
//     归墟是**向心**的；弧度只留一点点，近似直线内收；
//  3. 重心上移：上半奔流的白，下半留深黑 = 墟的"深"。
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

	// 峡口：收束点（水脉汇入处）与菱形中心（略低于收束点）
	mx, my := 128.0, 166.0
	dx, dy := 128.0, 180.0

	// 五条水脉：上缘起点散开；中央最粗、两侧渐细；
	// 控制点沿外侧轻微鼓（~1/12 弧度），末端收细流进峡口。
	ribs := []struct {
		startX float64
		wStart float64
		wEnd   float64
		bulge  float64 // 正值 = 向外鼓；中央为 0
	}{
		{44, 13, 4, 1.0},
		{78, 17, 4.5, 0.7},
		{128, 24, 6, 0},
		{178, 17, 4.5, -0.7},
		{212, 13, 4, -1.0},
	}
	for _, r := range ribs {
		sx, sy := r.startX, 46.0
		// 终点：收束点两侧让开一点，外侧脉让得多（漏斗形）
		ex := mx + (sx-mx)*0.10
		ey := my
		cx := (sx+ex)/2 + r.bulge*9
		cy := sy + (ey-sy)*0.45
		drawTaperedRibbon(img, size, scale, sx, sy, ex, ey, cx, cy, r.wStart, r.wEnd, white)
	}

	// 菱形峡口：两层，越里越深 —— "流进去就没了"
	drawDiamond(img, size, dx, dy, 21*scale, core)
	drawDiamond(img, size, dx, dy, 11*scale, abyss)
}

// drawDiamond 画实心菱形（|x|+|y| 圆盘，2×2 超采样抗锯齿）。
func drawDiamond(img *image.RGBA, size int, cx, cy, r float64, col color.Color) {
	if r < 1 {
		r = 1
	}
	x0, x1 := int(math.Floor(cx-r))-1, int(math.Ceil(cx+r))+1
	y0, y1 := int(math.Floor(cy-r))-1, int(math.Ceil(cy+r))+1
	dr, dg, db, _ := col.RGBA()
	dr, dg, db = dr/257, dg/257, db/257
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			if x < 0 || y < 0 || x >= size || y >= size {
				continue
			}
			var hit int
			for sy := 0; sy < 2; sy++ {
				for sx := 0; sx < 2; sx++ {
					px := float64(x) + float64(sx)/2 + 0.25
					py := float64(y) + float64(sy)/2 + 0.25
					if math.Abs(px-cx)+math.Abs(py-cy) <= r {
						hit++
					}
				}
			}
			if hit == 0 {
				continue
			}
			if hit == 4 {
				img.Set(x, y, col)
				continue
			}
			br, bg, bb, _ := img.At(x, y).RGBA()
			br, bg, bb = br/257, bg/257, bb/257
			img.Set(x, y, color.RGBA{
				uint8((dr*uint32(hit) + br*uint32(4-hit)) / 4),
				uint8((dg*uint32(hit) + bg*uint32(4-hit)) / 4),
				uint8((db*uint32(hit) + bb*uint32(4-hit)) / 4),
				255,
			})
		}
	}
}

// drawIconSmall 是 16/24px 的**整数网格简化版**：
// 三条竖脉（中央加粗）→ 漏斗两笔 → 菱形峡口 3×3，零灰边。
// 按 16 格定义，24px 以 unit=1.5 最近邻放大。
func drawIconSmall(img *image.RGBA, size int) {
	unit := float64(size) / 16.0
	radius := 5.5
	// 底：圆角矩形（16 网格近似）
	for gy := 0; gy < 16; gy++ {
		for gx := 0; gx < 16; gx++ {
			if !inRoundedRect(float64(gx)+0.5, float64(gy)+0.5, 16, 16, radius) {
				continue
			}
			col := mix(deepTop, deepBot, (float64(gy)+0.5)/16)
			x0, y0 := int(math.Round(float64(gx)*unit)), int(math.Round(float64(gy)*unit))
			x1, y1 := int(math.Round(float64(gx+1)*unit)), int(math.Round(float64(gy+1)*unit))
			for y := y0; y < y1 && y < size; y++ {
				for x := x0; x < x1 && x < size; x++ {
					img.Set(x, y, col)
				}
			}
		}
	}
	put := func(gx, gy int, col color.Color) {
		x0, y0 := int(math.Round(float64(gx)*unit)), int(math.Round(float64(gy)*unit))
		x1, y1 := int(math.Round(float64(gx+1)*unit)), int(math.Round(float64(gy+1)*unit))
		for y := y0; y < y1 && y < size; y++ {
			for x := x0; x < x1 && x < size; x++ {
				img.Set(x, y, col)
			}
		}
	}
	// 三条水脉（16 网格）：左右细、中央粗
	for row := 3; row <= 7; row++ {
		put(4, row, white)
		put(7, row, white)
		put(8, row, white)
		put(11, row, white)
	}
	// 漏斗：两笔内收
	put(5, 8, white)
	put(10, 8, white)
	put(6, 9, white)
	put(9, 9, white)
	put(7, 10, white)
	put(8, 10, white)
	// 菱形峡口 3×3（core）+ 中心 1×1（abyss）
	put(7, 11, core)
	put(8, 11, core)
	put(6, 12, core)
	put(7, 12, core)
	put(8, 12, core)
	put(9, 12, core)
	put(7, 13, core)
	put(8, 13, core)
	put(7, 12, abyss)
	put(8, 12, abyss)
}

func mix(a, b color.RGBA, t float64) color.RGBA {
	return color.RGBA{
		uint8(float64(a.R) + (float64(b.R)-float64(a.R))*t),
		uint8(float64(a.G) + (float64(b.G)-float64(a.G))*t),
		uint8(float64(a.B) + (float64(b.B)-float64(a.B))*t),
		255,
	}
}

// drawTaperedRibbon 画一条**由粗到细**的二次贝塞尔曲线（圆头收尖）。
//
// 水脉"流进"峡口，不该是等宽的 —— 末端收细才像流进去。
func drawTaperedRibbon(img *image.RGBA, size int, scale float64,
	x0, y0, x1, y1, cx, cy, wStart, wEnd float64, col color.Color) {
	const steps = 300
	for i := 0; i <= steps; i++ {
		t := float64(i) / steps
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
	minX, maxX := int(float64(cx)-r-1), int(float64(cx)+r+1)
	minY, maxY := int(float64(cy)-r-1), int(float64(cy)+r+1)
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
	cx, cy := x, y
	if x < r {
		cx = r
	}
	if x > w-r {
		cx = w - r
	}
	if y < r {
		cy = r
	}
	if y > h-r {
		cy = h - r
	}
	if (cx != x || cy != y) && (x-cx)*(x-cx)+(y-cy)*(y-cy) > r*r {
		return false
	}
	return true
}
