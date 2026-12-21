package main

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"guixu/internal/environment/detect"
	"guixu/internal/platform/windows/wifiprofiles"
	"guixu/internal/spec"
	product "guixu/internal/ui"
)

// Exercise real page layouts without clicking any management action.
func TestPageWheel(t *testing.T) {
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	t.Setenv("GUIXU_DATA_ROOT", filepath.Join(root, "guixu"))
	inv := new(app.Invalidator)
	m := product.NewModel()
	wireHostedVersions(m, inv)
	wireImportLink(m, inv)
	m.SetRemoteLoader(func(_ string, deliver func(product.RemoteVersions)) {
		rows := make([]product.VersionRow, 37)
		for i := range rows {
			tag := fmt.Sprintf("v1.%d", i)
			rows[i] = product.VersionRow{Version: tag, Tag: tag}
		}
		deliver(product.RemoteVersions{Rows: rows})
	})
	w := newWheelPage(root, inv)
	defer w.close()
	settings := product.NewSettings(root)
	pages := []softwarePage{
		{id: "home", view: func(c ui.C) { m.Page(c, func(string) {}) }},
		{id: "settings", view: settings.Page},
		{id: "quickwheel", view: w.view}, {id: "nettest", view: newNetworkView(inv)},
		{id: "lan", view: lanView(inv, fixtureLANLinks)},
		{id: "publicip", view: ipView(inv, fixtureIPAdapters, func(context.Context, bool) (string, error) { return "192.0.2.1", nil })},
		{id: "wifi", view: wifiView(t.Context(), func() ([]wifiprofiles.Network, error) { return nil, nil }, nil, nil, func(fn func()) { inv.Post(fn) })},
		{id: "portkill", view: portReleaseView(inv, func(uint16) ([]releaseRow, error) { return nil, nil }, nil)},
		{id: "sysinfo", view: newSystemReportView(inv)},
		// envcheck 打开即自动查询官方版本（出网）：布局巡检改用假数据页，既不联网也不让回填抖动位移。
		{id: "envcheck", view: environmentView(inv, func(context.Context) []detect.ToolInfo {
			return []detect.ToolInfo{
				{Name: "git", Display: "Git", Version: "2.50.0", Status: detect.StatusInstalled},
				{Name: "python", Display: "Python", Status: detect.StatusMissing, Hint: "未安装，请到官网安装"},
			}
		}, nil, environmentLinks{}, nil, nil)},
		{id: "frpc", view: frpcPage(t.Context(), inv, root)}, {id: "wsl", view: newWslWorkspace(inv)},
	}
	pages = append(pages, windowsPackagePages(inv)...)
	pages = append(pages, installerPages(inv)...)
	pages = append(pages, archivePages(product.NewModel(), inv)...)
	for _, s := range spec.All() {
		if !s.Hidden {
			pages = append(pages, softwarePage{id: s.ID, view: func(c ui.C) { m.Select(s.ID); m.Hosted(c) }})
		}
	}
	for _, p := range pages {
		t.Run(p.id, func(t *testing.T) {
			shell := product.NewShell()
			page := ui.NewPage(ui.PageConfig{Invalidator: inv, View: func(c ui.C) { shell.Page(c, p.view) }})
			session, err := headless.Open(ui.Configure(page, app.Config{Width: 640, Height: 440}), nil, headless.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			d := session.Driver()
			frame := func() app.Snapshot {
				t.Helper()
				if err := d.Paint(); err != nil {
					t.Fatal(err)
				}
				return d.Snapshot()
			}
			frame()
			check := func(t *testing.T) {
				before := frame()
				// Track unambiguous content labels, excluding the independent sidebar.
				const railWidth = 64
				type pos struct {
					y     float32
					count int
				}
				positions := func(f app.Snapshot) map[string]pos {
					r := map[string]pos{}
					for _, l := range f.Labels {
						if l.Bounds.X >= railWidth && l.Value != "" {
							p := r[l.Value]
							r[l.Value] = pos{l.Bounds.Y, p.count + 1}
						}
					}
					return r
				}
				start := positions(before)
				overflow := false
				for _, l := range before.Labels {
					if l.Bounds.X >= railWidth && l.Bounds.Y+l.Bounds.Height > 441 {
						overflow = true
					}
				}
				ys := []float32{410, 350, 290, 220, 160, 100}
				x := float32(410)
				for _, h := range before.Hits {
					if h.Role == gfx.RoleColumnHeader && h.Label == "版本" {
						x = h.Bounds.X + 5
						ys = []float32{h.Bounds.Y + h.Bounds.Height + 25}
						overflow = true // The fixture has 37 release rows.
						break
					}
				}
				for _, y := range ys {
					if err := d.Scroll(gfx.ScrollEvent{X: x, Y: y, DeltaY: 12, Precise: true}); err != nil {
						continue
					}
					after := positions(frame())
					for k, a := range after {
						b := start[k]
						if a.count == 1 && b.count == 1 && a.y < b.y-1 {
							if err := d.Scroll(gfx.ScrollEvent{X: x, Y: y, DeltaY: -9600, Precise: true}); err != nil {
								t.Fatal(err)
							}
							back := positions(frame())[k]
							if back.count != 1 || math.Abs(float64(back.y-b.y)) > 1 {
								t.Fatalf("未滚回：%s %v → %v → %v", k, b, a, back)
							}
							t.Log("滚动并返回")
							return
						}
					}
				}
				if overflow {
					t.Fatal("正文超出窗口且未观察到滚动")
				}
				t.Log("未观察到纵向溢出或位移")
			}
			check(t)
			tabs := map[string][]string{"settings": {"外观主题", "常规偏好", "存储目录", "系统管理", "关于与更新"}, "wsl": {"发行版", "添加", "版本", "端口", "USB", "维护"}}
			if _, ok := spec.Get(p.id); ok {
				tabs[p.id] = []string{"版本管理"}
			}
			for _, tab := range tabs[p.id] {
				t.Run(tab, func(t *testing.T) {
					for _, h := range frame().Hits {
						if (h.Role == gfx.RoleButton || h.Role == gfx.RoleTab) && h.Label == tab {
							if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
								t.Fatal(err)
							}
							frame()
							check(t)
							return
						}
					}
					t.Fatal("没有分区入口", tab)
				})
			}
		})
	}
}
