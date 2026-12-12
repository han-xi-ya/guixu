package main

// 临时勘察件（用完删除）：PageShell 滚动区内 Fill/Grow 的高度语义。

import (
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	gx "guixu/internal/ui"
)

func TestScratchShellBounds(t *testing.T) {
	for _, size := range [][2]int{{1080, 720}, {640, 440}} {
		inv := new(app.Invalidator)
		page := ui.NewPage(ui.PageConfig{Invalidator: inv, View: func(c ui.C) {
			shell := gx.PageShell{
				ID: "scratch", Kind: "网络工具", Title: "微信 ClawBot",
				Summary: "这是一段用于测量头部高度的摘要行文字，用于观察滚动区视口 bounds 的语义与随宽度的换行变化。",
			}
			shell.View(c, func(tab string) {
				ui.Column(c).Grow(1).Children(func() {
					ui.Column(c.Key("grow-block")).Grow(1).Background(c.Theme().Muted).Children(func() {
						ui.Text(c.Key("top-mark"), "TOPMARK")
					})
					gx.Button(c.Key("bottom-btn"), "底部钮", gx.ButtonInline).Outline()
				})
			})
		}})
		s, err := headless.Open(ui.Configure(page, app.Config{Width: size[0], Height: size[1]}), nil, headless.Options{})
		if err != nil {
			t.Fatal(err)
		}
		d := s.Driver()
		for range 3 {
			if err := d.Paint(); err != nil {
				t.Fatal(err)
			}
		}
		f := d.Snapshot()
		for _, l := range f.Labels {
			if l.Value == "TOPMARK" {
				t.Logf("%dx%d TOPMARK y=%.0f", size[0], size[1], l.Bounds.Y)
			}
		}
		for _, h := range f.Hits {
			if h.Label == "底部钮" {
				t.Logf("%dx%d 底部钮 y=%.0f (窗口高 %d)", size[0], size[1], h.Bounds.Y, size[1])
			}
		}
		// 滚到底再看钮的位置：若外层滚动区把内容拉高，说明 Grow 在滚动里被撑开。
		if err := d.Scroll(gfx.ScrollEvent{X: float32(size[0]) * 0.5, Y: float32(size[1]) * 0.7, DeltaY: 2000, Precise: true}); err != nil {
			t.Log("scroll err:", err)
		}
		for _, h := range d.Snapshot().Hits {
			if h.Label == "底部钮" {
				t.Logf("%dx%d 下滚后钮 y=%.0f", size[0], size[1], h.Bounds.Y)
			}
		}
		s.Close()
	}
}
