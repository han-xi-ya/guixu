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

func TestSettingsFrames(t *testing.T) {
	root := isolateRoot(t)
	for _, mode := range []ThemeMode{ThemeLight, ThemeDark} {
		for _, width := range []int{640, 1080} {
			name := fmt.Sprintf("%s-%dx720", mode, width)
			t.Run(name, func(t *testing.T) {
				s, p := NewShell(), NewSettings(root)
				s.Select("", PageSettings)
				s.SetThemeChoice(mode)
				p.Prefs.Theme = mode.String()
				p.OnOpenSystemTool = func(string) error { return fmt.Errorf("权限不足") }
				pal := s.Palette()
				page := ui.NewPage(ui.PageConfig{Theme: &pal, View: func(c ui.C) { s.Page(c, p.Page) }})
				session, err := headless.Open(ui.Configure(page, app.Config{Width: width, Height: 720}), nil, headless.Options{})
				if err != nil {
					t.Fatal(err)
				}
				defer session.Close()
				d := session.Driver()
				frame := visualFrame(t, d)
				if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
					if err := session.Screenshot(filepath.Join(dir, "gx-settings-"+name+".png")); err != nil {
						t.Fatal(err)
					}
				}
				anchor := visualHit(t, frame, gfx.RoleButton, "常规偏好").Bounds
				for _, section := range []string{"系统管理", "常规偏好", "关于与更新", "外观主题", "存储目录"} {
					h := visualHit(t, frame, gfx.RoleButton, section)
					if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
						t.Fatal(err)
					}
					frame = visualFrame(t, d)
					if got := visualHit(t, frame, gfx.RoleButton, "常规偏好").Bounds; got != anchor {
						t.Fatalf("切到 %s 后导航移动：%v → %v", section, anchor, got)
					}
					if p.section != section {
						t.Fatalf("未进入 %s", section)
					}
					if section == "系统管理" {
						open := visualHit(t, frame, gfx.RoleButton, "用记事本打开")
						if err := d.Click(open.Bounds.X+open.Bounds.Width/2, open.Bounds.Y+open.Bounds.Height/2); err != nil {
							t.Fatal(err)
						}
						frame = visualFrame(t, d)
						// 网格布局下"下一工具"在右侧同行，不能用它的 Y 兜底；
						// 只验核心意图：失败话术出现在按钮下方、完整可见不裁切。
						note := visualLabel(t, frame, "打开系统 hosts 文件失败：权限不足")
						if !within(gfx.Rect{Width: float32(width), Height: 720}, note.Bounds) ||
							note.Clipped && !within(note.Clip, note.Bounds) ||
							note.Bounds.Y < open.Bounds.Y+open.Bounds.Height {
							t.Fatalf("失败原因未完整显示在操作下方：%+v", note)
						}
						if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
							if err := session.Screenshot(filepath.Join(dir, "gx-settings-tool-error-"+name+".png")); err != nil {
								t.Fatal(err)
							}
						}
					}
				}
			})
		}
	}
}
