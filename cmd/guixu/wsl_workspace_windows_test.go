package main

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

// TestWslWorkspaceNavigation pins the hanxi-style focused pane shape: the tab
// strip stays in the page toolbar above every pane, and each pane's cards and
// primary controls arrive after scrolling the shared scroll region.
func TestWslWorkspaceNavigation(t *testing.T) {
	flat := []string{"控制台与安装", "发行版实例", "版本管理", "资源与配置", "USB 设备", "系统维护"}
	groups := []struct {
		short string
		full  string
		cards []string
	}{
		{"就绪", "就绪检测", []string{"就绪检测", "逐项体检", "检查 / 刷新本机"}},
		{"发行版", "本机发行版", []string{"本机发行版", "刷新已注册实例"}},
		{"添加", "添加实例", []string{"添加实例", "官方商店", "tar 导入"}},
		{"版本", "本体版本", []string{"WSL 官方版本", "官方文档"}},
		{"端口", "端口转发", []string{"本机 WSL 端口规则"}},
		{"USB", "USB 直通", []string{"本机 USB 直通"}},
		{"维护", "配置维护", []string{"WSL 配置与资源", "WSL 系统维护"}},
	}
	for _, width := range []int{400, 900} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			tabLabel := func(g struct {
				short string
				full  string
				cards []string
			}) string {
				if width >= 640 {
					return g.full
				}
				return g.short
			}
			inv := new(app.Invalidator)
			p := ui.NewPage(ui.PageConfig{Invalidator: inv, View: newWslWorkspace(inv)})
			s, err := headless.Open(ui.Configure(p, app.Config{Width: width, Height: 720}), nil, headless.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			d := s.Driver()
			paint := func() *app.Snapshot {
				t.Helper()
				if err := d.Paint(); err != nil {
					t.Fatal(err)
				}
				snap := d.Snapshot()
				return &snap
			}
			click := func(label string) {
				t.Helper()
				for _, h := range paint().Hits {
					if h.Label == label {
						if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
							t.Fatal(err)
						}
						return
					}
				}
				t.Fatalf("missing tab %s", label)
			}
			first := paint()
			for _, old := range flat {
				for _, h := range first.Hits {
					if h.Label == old {
						t.Fatalf("%s 仍是旧平铺入口", old)
					}
				}
			}
			for i, g := range groups {
				if i > 0 {
					click(tabLabel(g))
				}
				seen := map[string]bool{}
				for step := range 24 {
					snap := paint()
					if step == 0 {
						for _, tg := range groups {
							if !hasLabel(snap.Labels, tabLabel(tg)) {
								t.Fatalf("%s 页签顶部缺少工具栏页签 %s", tabLabel(g), tabLabel(tg))
							}
						}
					}
					for _, l := range snap.Labels {
						seen[l.Value] = true
					}
					if err := d.Scroll(gfx.ScrollEvent{X: float32(width) / 2, Y: 400, DeltaY: 96, Precise: true}); err != nil {
						t.Fatal(err)
					}
				}
				for _, card := range g.cards {
					if !seen[card] {
						t.Fatalf("%s 页内未串起 %s", tabLabel(g), card)
					}
				}
				if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
					if err := s.Screenshot(filepath.Join(dir, fmt.Sprintf("wsl-%d-%d.png", width, i))); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

func hasLabel(labels []app.Label, want string) bool {
	for _, l := range labels {
		if l.Value == want {
			return true
		}
	}
	return false
}

// TestWslResourceLimits pins the band's 资源上限 reading to the config page's own
// value lookup: written keys report their value, missing keys stay out instead of
// being filled with a guessed default.
func TestWslResourceLimits(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"[wsl2]\nmemory=4GB\nprocessors=8\n", "内存 4GB · 处理器 8"},
		{"[wsl2]\nProcessors=2\n", "处理器 2"},
		{"[wsl2]\n", ""},
		{"", ""},
		{"[wsl2]\nmemory=4GB\n[wsl2 broken\n", ""},
	} {
		if got := wslResourceLimits(wcfgDoc{raw: tc.raw}); got != tc.want {
			t.Errorf("%q → %q, want %q", tc.raw, got, tc.want)
		}
	}
}

// TestWslFactsBandNoGuessing keeps an unread overview honest: the band says it has
// not read anything yet and never paints a zero as a machine fact.
func TestWslFactsBandNoGuessing(t *testing.T) {
	var job ipJob[wslFacts]
	inv := new(app.Invalidator)
	p := ui.NewPage(ui.PageConfig{Invalidator: inv, View: func(c ui.C) {
		wslFactsBand(c.Key("band"), &job, func() {})
	}})
	s, err := headless.Open(ui.Configure(p, app.Config{Width: 700, Height: 500}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Driver().Paint(); err != nil {
		t.Fatal(err)
	}
	snap := s.Driver().Snapshot()
	if !hasLabel(snap.Labels, "尚未读取") {
		t.Fatal("未读取时应说明尚未读取")
	}
	for _, l := range snap.Labels {
		switch l.Value {
		case "发行版 0", "运行中 0", "资源上限 ":
			t.Fatalf("总览带凭空画了读数：%q", l.Value)
		}
	}
}
