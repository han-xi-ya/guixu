package main

import (
	"image/color"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	gx "guixu/internal/ui"
)

func TestCaptionMatchesWorkspacePixels(t *testing.T) {
	shell := gx.NewShell()
	shell.SetThemeChoice(gx.ThemeLight)
	pal := shell.Palette()
	page := ui.PageConfig{Theme: &pal, View: func(c ui.C) { shell.Page(c, func(c ui.C) { ui.Text(c, "工作区") }) }}
	cfg := app.Config{Title: "归墟 guixu", Width: 640, Height: 400}
	configureCaption(&cfg, &page)
	s, err := headless.Open(ui.Configure(ui.NewPage(page), cfg), nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var previous color.RGBA
	for _, mode := range []gx.ThemeMode{gx.ThemeLight, gx.ThemeDark, gx.ThemeLight} {
		shell.SetThemeChoice(mode)
		shell.SyncPalette(&pal)
		if err := s.Driver().Paint(); err != nil {
			t.Fatal(err)
		}
		img, err := s.Image()
		if err != nil {
			t.Fatal(err)
		}
		caption := img.RGBAAt(320, 16)
		border := cfg.WindowBorderColor()
		channel := func(v float64) uint8 { return uint8(v*255 + 0.5) }
		if got := (color.RGBA{R: channel(border.Red), G: channel(border.Green), B: channel(border.Blue), A: channel(border.Alpha)}); got != caption {
			t.Fatalf("%s 系统边框请求色=%v，标题栏=%v", mode, got, caption)
		}
		if caption == previous || caption.A != 255 {
			t.Fatalf("%s 标题栏=%v 上一帧=%v（换档没落到屏上）", mode, caption, previous)
		}
		// 背景统一（机主要求：不许有两块皮的色差）：同一水平线上侧栏与页面底同色。
		rail, body := img.RGBAAt(2, 300), img.RGBAAt(70, 300)
		if rail != body || rail.A != 255 {
			t.Fatalf("%s 侧栏与页面背景有色差：侧栏=%v 页面=%v", mode, rail, body)
		}
		// 主色淡渐变确实落到了屏上：顶端与标题栏接得上（无缝），底端比顶端深一档但仍在淡范围内。
		top, bottom := img.RGBAAt(70, 33), img.RGBAAt(70, 396)
		if top != caption {
			t.Fatalf("%s 渐变顶端与标题栏接缝：顶端=%v 标题栏=%v", mode, top, caption)
		}
		if delta := channelDelta(bottom, top); delta <= 0 || delta > 32 {
			t.Fatalf("%s 背景渐变不对（顶端=%v 底端=%v 相差 %d）", mode, top, bottom, delta)
		}
		t.Logf("%s 标题栏=#%02x%02x%02x，侧栏=页面底 #%02x%02x%02x，底端 #%02x%02x%02x",
			mode, caption.R, caption.G, caption.B, rail.R, rail.G, rail.B, bottom.R, bottom.G, bottom.B)
		previous = caption
	}
}

// channelDelta 是两个像素里差得最多的那个通道差（渐变"淡不淡"就按这个量看）。
func channelDelta(a, b color.RGBA) int {
	delta := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	return max(delta(a.R, b.R), max(delta(a.G, b.G), delta(a.B, b.B)))
}
