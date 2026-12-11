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

// TestWslWorkspaceNavigation pins the collapsed shape: three corner tabs on the
// shared shell, the overview band under the header, and the seven original views
// hanging inside their groups so each one's content still arrives after scrolling.
func TestWslWorkspaceNavigation(t *testing.T) {
	flat := []string{"控制台与安装", "发行版实例", "版本管理", "资源与配置", "端口转发", "USB 设备", "系统维护"}
	groups := []struct {
		tab   string
		cards []string
	}{
		{"发行版", []string{"刷新已注册实例"}},
		{"WSL 本体", []string{"检查 / 刷新本机", "官方文档", "WSL 配置与资源"}},
		{"集成", []string{"本机 WSL 端口规则", "本机 USB 直通", "WSL 系统维护"}},
	}
	for _, width := range []int{400, 900} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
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
				t.Fatalf("missing corner tab %s", label)
			}
			// 默认落在第一组，平铺标签不再出现，头部下有总览状态带。
			first := paint()
			for _, old := range flat {
				for _, h := range first.Hits {
					if h.Label == old {
						t.Fatalf("%s 仍是平铺标签", old)
					}
				}
			}
			if !hasLabel(first.Labels, "本机现状") {
				t.Fatal("头部下缺少总览状态带")
			}
			for i, g := range groups {
				if i > 0 {
					click(g.tab)
				}
				seen := map[string]bool{}
				for step := range 24 {
					snap := paint()
					if step == 0 && !hasLabel(snap.Labels, "本机现状") {
						t.Fatalf("%s 标签顶部缺少总览状态带", g.tab)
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
						t.Fatalf("%s 组内未串起 %s", g.tab, card)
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
