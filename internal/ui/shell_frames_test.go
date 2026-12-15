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
)

// Set GUIXU_FRAME_DIR to an existing directory to keep the native-rendered PNGs.
func TestShellNavigationFrames(t *testing.T) {
	isolateRoot(t)
	for _, mode := range []ThemeMode{ThemeLight, ThemeDark} {
		for _, size := range [][2]int{{640, 440}, {1080, 680}, {1200, 780}} {
			name := fmt.Sprintf("%s-%dx%d", mode, size[0], size[1])
			t.Run(name, func(t *testing.T) {
				s, m := NewShell(), NewModel()
				m.OnCheckUpdates = func(map[string]string, func(string, string, string)) { t.Fatal("渲染页面不应发起更新检查") }
				nav := s.navItems()
				s.OnPalette = m.FocusWorkbenchSearch
				for _, item := range []NavItem{
					{ID: "quickwheel", Label: "快捷轮盘", Category: "desktop"},
					{ID: "nettest", Label: "网络测试", Category: "network"},
					{ID: "lan", Label: "局域网扫描", Category: "network"},
					{ID: "publicip", Label: "IP 查看", Category: "network"},
					{ID: "wifi", Label: "Wi-Fi 密码", Category: "network"},
					{ID: "portkill", Label: "释放端口", Category: "system"},
					{ID: "sysinfo", Label: "电脑系统信息", Category: "system"},
					{ID: "nanazip", Label: "NanaZip", Category: "system"},
				} {
					m.AddApplicationPage(item)
					nav = append(nav, item)
				}
				if err := s.SetNav(nav); err != nil {
					t.Fatal(err)
				}
				s.SetThemeChoice(mode)
				pal := s.Palette()
				page := ui.NewPage(ui.PageConfig{Theme: &pal, View: func(c ui.C) {
					s.Page(c, func(c ui.C) { m.Page(c, func(id string) { s.Select(id, PageHosted) }) })
				}})
				session, err := headless.Open(ui.Configure(page, app.Config{Width: size[0], Height: size[1]}), nil, headless.Options{})
				if err != nil {
					t.Fatal(err)
				}
				defer session.Close()
				frame := visualFrame(t, session.Driver())
				home := visualHit(t, frame, gfx.RoleButton, PageHome.String())
				settings := visualHit(t, frame, gfx.RoleButton, PageSettings.String())
				if !home.Selected || settings.Selected || settings.Bounds.Y < float32(size[1])-80 {
					t.Fatalf("导航选中或底部锚点不正确：home=%+v settings=%+v", home, settings)
				}
				d := session.Driver()
				rail := gfx.Rect{Width: railWidthFor(float32(size[0])), Height: float32(size[1])}
				if size[0] >= 900 {
					for _, name := range []string{"工作台", "桌面影音", "投屏互联", "网络工具", "设置"} {
						label := visualLabel(t, frame, name)
						if !within(rail, label.Bounds) {
							t.Fatalf("%s 不在一级导航内", name)
						}
					}
				}
				edge := false
				for _, p := range frame.Primitives {
					if p.Kind != app.RectanglePrimitive {
						continue
					}
					edge = edge || (p.Bounds == rail && p.Color == activeChrome && (!p.Clipped || within(p.Clip, rail)))
				}
				if !edge {
					t.Fatal("轨道背景未贴边")
				}
				for _, label := range frame.Labels {
					if within(rail, label.Bounds) && (!label.Clipped || within(label.Clip, label.Bounds)) {
						testContrast(t, frame, label)
					}
				}
				if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
					if err := session.Screenshot(filepath.Join(dir, "gx-shell-"+name+".png")); err != nil {
						t.Fatal(err)
					}
					tab := visualHit(t, frame, gfx.RoleButton, "模块目录").Bounds
					if err := d.Click(tab.X+tab.Width/2, tab.Y+tab.Height/2); err != nil {
						t.Fatal(err)
					}
					frame = visualFrame(t, d)
					if err := session.Screenshot(filepath.Join(dir, "gx-catalog-"+name+".png")); err != nil {
						t.Fatal(err)
					}
				}
				for _, label := range []string{PageSettings.String(), PageHome.String()} {
					h := visualHit(t, frame, gfx.RoleButton, label)
					if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
						t.Fatal(err)
					}
					frame = visualFrame(t, d)
					if label == PageSettings.String() || label == PageHome.String() {
						h := visualHit(t, frame, gfx.RoleButton, label)
						if !h.Selected || h.Bounds.Width != home.Bounds.Width {
							t.Fatalf("折叠导航没有保持紧凑选中态：%+v", h)
						}
					}
				}
				if !visualHit(t, frame, gfx.RoleButton, PageHome.String()).Selected {
					t.Fatal("展开侧栏后工作台选中态丢失")
				}
			})
		}
	}
}
