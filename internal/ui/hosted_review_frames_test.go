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

func TestHostedReviewFrames(t *testing.T) {
	dir := os.Getenv("GUIXU_FRAME_DIR")
	if dir == "" {
		t.Skip("set GUIXU_FRAME_DIR to export review frames")
	}
	for _, software := range spec.All() {
		t.Run(software.ID, func(t *testing.T) {
			renderHostedFrames(t, dir, software)
		})
	}
}

func renderHostedFrames(t *testing.T, dir string, software spec.Spec) {
	const version = "1.1.2"
	id := software.ID
	seed(t, isolateRoot(t), id, version, ledger.KindFetch, true)
	for _, width := range []int{1200, 1080, 640} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			s, m := NewShell(), NewModel()
			process := ProcessView{Active: version}
			if id == "rufus" {
				m.SetPresence(map[string]string{id: "运行中"})
				m.SetRunningInstances(map[string][]InstanceStatus{id: {{PID: 4128, Origin: "本地", Version: version, Uptime: "4 小时 58 分"}}})
				process.Rows = []ProcessRow{{Label: "本地 · " + version + " · PID 4128"}}
			} else {
				m.SetPresence(map[string]string{id: "未运行"})
			}
			m.Select(id)
			s.Select(id, PageHosted)
			p := HostedVersionPanel{Load: func(string) ([]LocalVersionRow, error) {
				return []LocalVersionRow{
					{Version: version, Selected: true, Directory: filepath.Join("X:/review", id, version)},
					{Version: "1.0.0", Directory: filepath.Join("X:/review", id, "1.0.0")},
				}, nil
			}}
			m.SetVersionsPanel(func(c ui.C, target string) { p.View(c, target, m) })
			proc := ProcessPanel{Load: func(done func(ProcessView, error)) { done(process, nil) }}
			proc.instances = m.running[id] // 与 SetProcessLoader 同口径：实例行左半取在场快照。
			m.SetProcessPanel(func(c ui.C, _ string) { proc.View(c) })
			m.BindImportLink(ImportLinkActions{
				Pick: func(string, func(string, error)) { t.Fatal("截图不应打开文件选择器") },
				Preview: func(string, string, string, func(string, func(func(error)), error)) {
					t.Fatal("截图不应预览导入")
				},
				Link: func(string, func(string, error)) { t.Fatal("截图不应创建快捷方式") },
			})
			m.SetActionRunner(func(string, string) (bool, string) { t.Fatal("review must not execute commands"); return false, "" })
			m.SetRemoteLoader(func(_ string, done func(RemoteVersions)) {
				done(RemoteVersions{Rows: []VersionRow{{Version: version, Tag: "v" + version}}})
			})
			s.SetThemeChoice(ThemeLight)
			palette := s.Palette()
			page := ui.NewPage(ui.PageConfig{Theme: &palette, View: func(c ui.C) { s.Page(c, m.Hosted) }})
			session, err := headless.Open(ui.Configure(page, app.Config{Width: width, Height: 720}), nil, headless.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			d := session.Driver()
			for i, name := range []string{"console", "versions", "releases"} {
				frame := visualFrame(t, d)
				if i == 1 {
					tab := visualHit(t, frame, gfx.RoleButton, "版本管理").Bounds
					console := visualHit(t, frame, gfx.RoleButton, "控制台").Bounds
					if tab.X < console.X+console.Width || tab.Y != console.Y || tab.Y > 48 || float32(width)-(tab.X+tab.Width) > 40 {
						t.Fatalf("页签未对齐右上角：console=%v versions=%v", console, tab)
					}
					if err := d.Click(tab.X+tab.Width/2, tab.Y+tab.Height/2); err != nil {
						t.Fatal(err)
					}
					frame = visualFrame(t, d)
				} else if i == 2 {
					if err := d.Scroll(gfx.ScrollEvent{X: float32(width - 80), Y: 600, DeltaY: 10000, Precise: true}); err != nil {
						t.Fatal(err)
					}
					frame = visualFrame(t, d)
				}
				switch i {
				case 0:
					if id == "piik" {
						continue
					} // Its service console is rendered by the Windows assembly test.
					visualLabel(t, frame, software.NameCN)
					if id == "rufus" {
						visualLabel(t, frame, "运行中")
						visualLabel(t, frame, "PID 4128")
						visualLabel(t, frame, "运行 4 小时 58 分")
					} else {
						visualLabel(t, frame, "未发现运行实例")
					}
				case 1:
					visualLabel(t, frame, "2 个版本")
					for _, hit := range frame.Hits {
						if hit.Label == "打开官方仓库" {
							t.Fatal("未提供仓库操作时仍展示了按钮")
						}
					}
				case 2:
					visualLabel(t, frame, "v"+version)
					title := visualLabel(t, frame, "远程可用版本").Bounds
					refresh := visualHit(t, frame, gfx.RoleButton, "刷新版本列表").Bounds
					if refresh.X <= title.X || refresh.Y >= title.Y+title.Height || refresh.Y+refresh.Height <= title.Y {
						t.Fatalf("刷新按钮不在标题同行右侧：title=%v refresh=%v", title, refresh)
					}
				}
				if err := session.Screenshot(filepath.Join(dir, fmt.Sprintf("%s-%s-%d.png", id, name, width))); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
