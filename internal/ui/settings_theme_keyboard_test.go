package ui

import (
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

func TestThemePreferenceKeyboardAndRestart(t *testing.T) {
	root := t.TempDir()
	if !t.Run("keyboard", func(t *testing.T) {
		d := openSettings(t, NewSettings(root))
		if err := d.ActivateWindow(); err != nil {
			t.Fatal(err)
		}
		clickNode(t, d, gfx.RoleButton, "外观主题") // 配色分段在外观主题页
		// 从固定导航继续 Tab，直到进入配色分段，再验证组内键盘操作。
		for i := 0; ; i++ {
			if i == 16 {
				t.Fatal("Tab 无法从设置导航进入配色分段")
			}
			if err := d.Key(gfx.KeyTab, 0); err != nil {
				t.Fatal(err)
			}
			if focused, _ := paintedThemeTabs(t, d); focused != "" {
				break
			}
		}

		for _, step := range []struct {
			key      gfx.Key
			focused  string
			selected string
		}{
			{gfx.KeyEnd, "跟随系统", "跟随系统"},
			{gfx.KeyLeft, "深色", "跟随系统"},
			{gfx.KeyEnter, "深色", "深色"},
			{gfx.KeyLeft, "浅色", "深色"},
			{gfx.KeyRight, "深色", "深色"},
			{gfx.KeyLeft, "浅色", "深色"},
			{gfx.KeySpace, "浅色", "浅色"},
		} {
			if err := d.Key(step.key, 0); err != nil {
				t.Fatalf("按键 %v：%v", step.key, err)
			}
			focused, selected := paintedThemeTabs(t, d)
			if focused != step.focused || selected != step.selected {
				t.Fatalf("按键 %v 后焦点=%q、选中=%q，期望焦点=%q、选中=%q",
					step.key, focused, selected, step.focused, step.selected)
			}
		}
	}) {
		return
	}

	// 上一个窗口已关闭；新窗口从同一个数据目录重新读取偏好。
	d := openSettings(t, NewSettings(root))
	clickNode(t, d, gfx.RoleButton, "外观主题")
	if _, selected := paintedThemeTabs(t, d); selected != "浅色" {
		t.Errorf("重新打开后选中 %q，未恢复键盘设置的浅色", selected)
	}
	if got := lineWith(t, d, "当前配色："); got != "当前配色：浅色" {
		t.Errorf("重新打开后的屏面档位为 %q，期望浅色", got)
	}
}

func paintedThemeTabs(t *testing.T, d *app.Driver) (focused, selected string) {
	t.Helper()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	frame := d.Snapshot()
	for _, hit := range frame.Hits {
		if hit.Role != gfx.RoleTab {
			continue
		}
		if hit.ID == frame.Focused {
			focused = hit.Label
		}
		if hit.Selected {
			if selected != "" {
				t.Fatalf("同时选中了 %q 和 %q", selected, hit.Label)
			}
			selected = hit.Label
		}
	}
	return focused, selected
}
