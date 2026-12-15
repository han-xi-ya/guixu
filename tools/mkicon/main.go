// mkicon 从几何参数直接画出归墟的图标（不依赖 SVG 渲染器）。
//
// 用法：
//
//	go run ./tools/mkicon assets/logo-256.png [size]   # 单张 PNG（默认 256）
//	go run ./tools/mkicon -ico assets/logo.ico          # 手写标准 ICO 容器（7 档 PNG 内嵌）
//
// 第六版「暖潭漩涡」（玻璃风圆形重设计）：深暖棕圆角底上一枚**正圆琥珀潭**，
// 玻璃质感 = 上缘高光弧 + 下缘暖光辉 + 左上斜向 gloss；三臂奶白漩涡自潭缘
// 卷入潭心深棕墟口 = 百川所归、流进去就没了。可爱化：潭缘溅起两粒水珠。
// 配色由深蓝整体转暖（品牌文档已同步）。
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
	bgTop    = color.RGBA{138, 61, 28, 255}   // #8a3d1c 深暖棕底（上）
	bgBot    = color.RGBA{74, 29, 16, 255}    // #4a1d10 深暖棕底（下）
	poolTop  = color.RGBA{255, 190, 105, 255} // #ffbe69 潭面（上，受光）
	poolBot  = color.RGBA{244, 124, 58, 255}  // #f47c3a 潭面（下，背光）
	mouthTop = color.RGBA{150, 58, 26, 255}   // #963a1a 裂隙口（上）
	mouthBot = color.RGBA{108, 38, 18, 255}   // #6c2612 裂隙底（最深）
	rimHi    = color.RGBA{255, 238, 196, 255} // #ffeec4 潭上缘高光
	glowLo   = color.RGBA{255, 168, 92, 255}  // #ffa85c 潭下缘暖光辉
	cream    = color.RGBA{255, 252, 245, 255} // #fffcf5 水脉/水珠（奶白）
)

// 主图几何（256 画布坐标系）：正圆潭 + 三臂漩涡 + 潭心墟口。
const (
	poolCX, poolCY = 128.0, 128.0 // 潭心（圆形构图居中）
	poolR          = 84.0         // 潭半径
	mouthR         = 15.0         // 墟口半径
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

// drawIcon 画归墟 logo 主图：暖潭漩涡（玻璃风圆形）。
//
// 视觉要点（第六版·漩涡方案）：
//  1. **正圆 = 潭**，居中；玻璃感靠三层几何光带——上缘高光弧、下缘暖光辉、
//     左上斜置 gloss（半透明白）；
//  2. **三臂漩涡自潭缘卷入潭心**（120° 旋转对称，每臂内扫 ~60°、由粗到细）——
//     同心圆+居中口 = 眼睛/煎蛋，旋转臂打破静态同心，且"卷进去消失"正是归墟；
//  3. 墟口 = 潭心深棕小圆，最后画，漩涡臂末端没入口下 = "流进去就没了"；
//  4. 潭缘右上一大一小两粒奶白水珠 = 可爱化的"溅起"。
func drawIcon(img *image.RGBA, size int) {
	s := float64(size)
	scale := s / 256.0

	// 底：整圆（r=128 铺满画布，四角透明）+ 暖色垂直渐变
	paint(img, size, scale,
		func(x, y float64) bool { return inEllipse(x, y, 128, 128, 128, 128) },
		func(y float64) color.RGBA { return mix(bgTop, bgBot, clamp01(y/256)) }, 1)

	inPool := func(x, y float64) bool { return inEllipse(x, y, poolCX, poolCY, poolR, poolR) }

	// 潭体：垂直渐变（上受光下背光）
	paint(img, size, scale, inPool,
		func(y float64) color.RGBA {
			return mix(poolTop, poolBot, clamp01((y-(poolCY-poolR))/(2*poolR)))
		}, 1)

	// 上缘高光弧：潭形 − 下移潭形
	paint(img, size, scale,
		func(x, y float64) bool {
			return inPool(x, y) && !inEllipse(x, y, poolCX, poolCY+7, poolR, poolR)
		},
		func(float64) color.RGBA { return rimHi }, 0.92)

	// 下缘暖光辉：潭形 − 上移潭形
	paint(img, size, scale,
		func(x, y float64) bool {
			return inPool(x, y) && !inEllipse(x, y, poolCX, poolCY-6, poolR, poolR)
		},
		func(float64) color.RGBA { return glowLo }, 0.65)

	// 左上斜置 gloss（半透明白，玻璃感的关键一刀）
	gx, gy, grx, gry, grot := 98.0, 90.0, 30.0, 10.0, -0.62
	paint(img, size, scale,
		func(x, y float64) bool {
			dx, dy := x-gx, y-gy
			rx := dx*math.Cos(grot) - dy*math.Sin(grot)
			ry := dx*math.Sin(grot) + dy*math.Cos(grot)
			return (rx/grx)*(rx/grx)+(ry/gry)*(ry/gry) <= 1 && inPool(x, y)
		},
		func(float64) color.RGBA { return color.RGBA{255, 255, 255, 255} }, 0.42)

	// 三臂漩涡：自潭外卷入潭心（先画臂、后画口 = 卷进去消失）。
	// 外端 r=96 **越过潭缘 84** 伸进底色环——否则底圆+潭圆+口圆=同心靶子。
	for k := range 3 {
		a0 := -90.0 + float64(k)*120.0
		drawSpiralArm(img, size, scale, 96, a0, 18, a0+62, 18, 7, cream)
	}

	// 墟口：潭心深棕小圆，最深，最后画
	paint(img, size, scale,
		func(x, y float64) bool { return inEllipse(x, y, poolCX, poolCY, mouthR, mouthR) },
		func(y float64) color.RGBA {
			return mix(mouthTop, mouthBot, clamp01((y-(poolCY-mouthR))/(2*mouthR)))
		}, 1)

	// 潭缘水珠（右上，一大一小）
	drawDiscAA(img, size, scale, 198, 84, 6, cream, 0.95)
	drawDiscAA(img, size, scale, 210, 104, 3.5, cream, 0.9)
}

// drawSpiralArm 画一条漩涡臂：从 (r0,a0) 沿阿基米德螺线卷到 (r1,a1)，由粗到细。
func drawSpiralArm(img *image.RGBA, size int, scale float64, r0, a0, r1, a1, w0, w1 float64, col color.RGBA) {
	const steps = 240
	for i := range steps + 1 {
		t := float64(i) / steps
		ang := (a0 + (a1-a0)*t) * math.Pi / 180
		r := r0 + (r1-r0)*t
		x := (poolCX + r*math.Cos(ang)) * scale
		y := (poolCY + r*math.Sin(ang)) * scale
		w := (w0 + (w1-w0)*t) * scale / 2
		drawDisc(img, size, int(x), int(y), w, col)
	}
}

// inEllipse 椭圆包含判定（画布 256 坐标系）。
func inEllipse(x, y, cx, cy, rx, ry float64) bool {
	dx := (x - cx) / rx
	dy := (y - cy) / ry
	return dx*dx+dy*dy <= 1
}

func clamp01(t float64) float64 {
	if t < 0 {
		return 0
	}
	if t > 1 {
		return 1
	}
	return t
}

// paint 用 256 坐标系掩码 + 纵向取色 + 全局透明度，2×2 超采样抗锯齿地画一块形状。
func paint(img *image.RGBA, size int, scale float64,
	mask func(x, y float64) bool, colAt func(y float64) color.RGBA, alpha float64) {
	for py := range size {
		for px := range size {
			var hit int
			for sy := range 2 {
				for sx := range 2 {
					x := (float64(px) + float64(sx)/2 + 0.25) / scale
					y := (float64(py) + float64(sy)/2 + 0.25) / scale
					if mask(x, y) {
						hit++
					}
				}
			}
			if hit == 0 {
				continue
			}
			col := colAt((float64(py) + 0.5) / scale)
			a := alpha * float64(hit) / 4
			dr, dg, db, da := img.At(px, py).RGBA()
			daf := float64(da/257) / 255 // 目标已有 alpha
			outA := a + daf*(1-a)
			if outA == 0 {
				continue
			}
			// 非预乘合成：src×a + dst×da×(1−a)，再除以合成果 alpha
			img.Set(px, py, color.RGBA{
				uint8((float64(col.R)*a + float64(dr/257)*daf*(1-a)) / outA),
				uint8((float64(col.G)*a + float64(dg/257)*daf*(1-a)) / outA),
				uint8((float64(col.B)*a + float64(db/257)*daf*(1-a)) / outA),
				uint8(outA * 255),
			})
		}
	}
}

// drawDiscAA 带超采样抗锯齿的实心圆（画布 256 坐标）。
func drawDiscAA(img *image.RGBA, size int, scale float64, cx, cy, r float64, col color.RGBA, alpha float64) {
	paint(img, size, scale,
		func(x, y float64) bool {
			dx, dy := x-cx, y-cy
			return dx*dx+dy*dy <= r*r
		},
		func(float64) color.RGBA { return col }, alpha)
}

// drawIconSmall 是 16/24px 的**整数网格简化版**：
// 正圆潭（r=6 手工点阵）+ 三臂漩涡（120° 旋转，各 4 格钩状）+ 墟口 2×2 + 上缘高光。
// 按 16 格定义，24px 以 unit=size/16 最近邻放大，零抗锯齿、零灰边。
func drawIconSmall(img *image.RGBA, size int) {
	unit := float64(size) / 16.0
	put := func(gx, gy int, col color.Color) {
		x0, y0 := int(math.Round(float64(gx)*unit)), int(math.Round(float64(gy)*unit))
		x1, y1 := int(math.Round(float64(gx+1)*unit)), int(math.Round(float64(gy+1)*unit))
		for y := y0; y < y1 && y < size; y++ {
			for x := x0; x < x1 && x < size; x++ {
				img.Set(x, y, col)
			}
		}
	}
	// 外轮廓圆走 AA（paint 带透明合成）：16px 下纯二值圆必成齿轮，
	// 只有外圈边缘允许 1px alpha 过渡；内部形状仍是整数格。
	s16 := float64(size) / 256.0 // 16 格坐标 ×16 = 256 坐标
	paint(img, size, s16,
		func(x, y float64) bool { return inEllipse(x, y, 128, 128, 120, 120) },
		func(y float64) color.RGBA { return mix(bgTop, bgBot, clamp01(y/256)) }, 1)
	// 只留三个元素——16 格塞不下更多（高光/水珠/支流全是噪点）：
	// 正圆潭 r=80（256 系）+ 2 格宽斜脉 + 墟口 2×2。
	paint(img, size, s16,
		func(x, y float64) bool { return inEllipse(x, y, 128, 128, 80, 80) },
		func(float64) color.RGBA { return poolBot }, 1)
	// 斜脉：左上 → 口，2 格宽（对角接入，绝不成"竖脉+口"的感叹号）
	for _, p := range [][2]int{{4, 1}, {5, 1}, {4, 2}, {5, 2}, {5, 3}, {6, 3}, {5, 4}, {6, 4}, {6, 5}, {7, 5}, {6, 6}, {7, 6}} {
		put(p[0], p[1], cream)
	}
	// 墟口 2×2（脉对角接其左上角）
	put(7, 7, mouthBot)
	put(8, 7, mouthBot)
	put(7, 8, mouthBot)
	put(8, 8, mouthBot)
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
// 水脉"流进"潭面，不该是等宽的 —— 末端收细才像流进去。
func drawTaperedRibbon(img *image.RGBA, size int, scale float64,
	x0, y0, x1, y1, cx, cy, wStart, wEnd float64, col color.Color) {
	const steps = 300
	for i := range steps + 1 {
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
