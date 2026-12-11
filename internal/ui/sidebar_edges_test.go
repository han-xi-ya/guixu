package ui

import (
	"fmt"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

func TestSidebarPaintTouchesClientEdges(t *testing.T) {
	shell := NewShell()
	shell.SetThemeChoice(ThemeLight)
	d := visualDriver(t, shell, nil)
	tk := tokensFor(shell.Palette())
	for _, size := range [][2]int{{1024, 720}, {640, 440}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			if err := d.Resize(size[0], size[1]); err != nil {
				t.Fatal(err)
			}
			frame := visualFrame(t, d)
			want := gfx.Rect{Width: railWidthFor(float32(size[0])), Height: float32(size[1])}
			for _, p := range frame.Primitives {
				if p.Kind != app.RectanglePrimitive || p.Color != tk.Sidebar || p.Bounds != want ||
					(p.Clipped && !within(p.Clip, want)) {
					continue
				}
				nav := visualHit(t, frame, gfx.RoleButton, "工作台").Bounds
				if !within(want, nav) || nav.X <= 0 || nav.Y <= 0 {
					t.Fatalf("导航内容未保留内边距：%+v", nav)
				}
				t.Logf("侧栏背景 %+v，首行导航 %+v", p.Bounds, nav)
				return
			}
			t.Fatalf("未绘制覆盖客户端左、上、底边的侧栏背景：期望 %+v", want)
		})
	}
}
