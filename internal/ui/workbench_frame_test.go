package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

func TestWorkbenchResponsiveFrame(t *testing.T) {
	root := isolateRoot(t)
	seed(t, root, "airsnip", "1.1.2", ledger.KindFetch, true)
	item, _ := spec.Get("airsnip")
	for _, width := range []int{400, 1080} {
		for _, mode := range []ThemeMode{ThemeLight, ThemeDark} {
			t.Run(fmt.Sprintf("%s-%d", mode, width), func(t *testing.T) {
				m := NewModel()
				shell := NewShell()
				shell.SetThemeChoice(mode)
				palette := shell.Palette()
				opened := ""
				m.workbenchFilter = "全部"
				p := ui.NewPage(ui.PageConfig{Theme: &palette, View: func(c ui.C) {
					ui.Column(c).Fill().Pad(space16).Background(c.Theme().Background).Children(func() {
						m.Page(c, func(id string) { opened = id })
					})
				}})
				s, err := headless.Open(ui.Configure(p, app.Config{Width: width, Height: 680}), nil, headless.Options{})
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				d := s.Driver()
				f := visualFrame(t, d)
				if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
					if err := s.Screenshot(filepath.Join(dir, fmt.Sprintf("workbench-%s-%d.png", mode, width))); err != nil {
						t.Fatal(err)
					}
				}
				b := visualHit(t, f, gfx.RoleButton, "打开"+item.NameCN).Bounds
				if b.X < 0 || b.X+b.Width > float32(width) {
					t.Fatalf("软件行超出窗口: %+v", b)
				}
				if err := d.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
					t.Fatal(err)
				}
				if err := d.Paint(); err != nil {
					t.Fatal(err)
				}
				if opened != item.ID {
					t.Fatalf("点击软件行打开了 %q", opened)
				}
			})
		}
	}
}
