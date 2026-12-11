package ui

import "github.com/vivaui/viva/gfx"

// Each stroke is a polyline on the same 24-unit grid.
func navGlyph(strokes ...[]int) gfx.Icon {
	i := gfx.Icon{ViewBox: 24, Stroke: 1.8, Cap: gfx.CapRound, Join: gfx.JoinRound}
	for _, p := range strokes {
		i.Commands = append(i.Commands, gfx.MoveTo(float32(p[0]), float32(p[1])))
		for n := 2; n < len(p); n += 2 {
			i.Commands = append(i.Commands, gfx.LineTo(float32(p[n]), float32(p[n+1])))
		}
	}
	return i
}

var navGlyphs = map[string]gfx.Icon{
	"工作台":         navGlyph([]int{2, 11, 12, 3, 22, 11}, []int{5, 9, 5, 21, 19, 21, 19, 9}),
	"桌面影音":        navGlyph([]int{3, 4, 21, 4, 21, 16, 3, 16, 3, 4}, []int{7, 21, 17, 21}),
	"开发工具":        navGlyph([]int{7, 7, 2, 12, 7, 17}, []int{17, 7, 22, 12, 17, 17}, []int{14, 4, 10, 20}),
	"投屏互联":        navGlyph([]int{15, 5, 21, 5, 21, 20, 15, 20, 15, 5}, []int{17, 7, 19, 7}, []int{3, 7, 11, 7, 11, 15, 3, 15, 3, 7}, []int{7, 15, 7, 18}, []int{4, 18, 10, 18}),
	"系统工具":        navGlyph([]int{18, 2, 13, 5, 12, 10, 3, 19, 5, 21, 14, 12, 19, 11, 22, 6, 17, 8, 15, 6, 18, 2}),
	"网络工具":        navGlyph([]int{2, 12, 7, 12, 10, 5, 14, 19, 17, 12, 22, 12}),
	"设置":          navGlyph([]int{3, 7, 9, 7}, []int{14, 7, 21, 7}, []int{9, 4, 14, 4, 14, 10, 9, 10, 9, 4}, []int{3, 17, 13, 17}, []int{17, 17, 21, 17}, []int{12, 14, 17, 14, 17, 20, 12, 20, 12, 14}),
	"关闭分类面板":      navGlyph([]int{15, 5, 8, 12, 15, 19}),
	"常用与最近":       navGlyph([]int{12, 2, 18, 4, 22, 10, 21, 16, 16, 21, 9, 22, 3, 17, 2, 10, 6, 4, 12, 2}, []int{12, 6, 12, 12, 16, 15}),
}

var folderGlyph = navGlyph([]int{2, 6, 9, 6, 11, 9, 22, 9, 21, 20, 3, 20, 2, 6})

func railWidthFor(width float32) float32 {
	if width >= 900 {
		return 164
	}
	return navRailWidth
}
