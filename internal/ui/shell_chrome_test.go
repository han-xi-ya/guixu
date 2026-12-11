package ui

import (
	"testing"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// TestShellTabsAndLoader pins the shared chrome: one header with the corner tabs
// in its top-right, the body of the active tab only, and the remote loader firing
// while (and only while) the versions tab is shown.
func TestShellTabsAndLoader(t *testing.T) {
	var tab string
	loads, frames := 0, 0
	d := visualDriver(t, NewShell(), func(c ui.C) {
		page := PageShell{
			ID:      "example",
			Kind:    "Windows 应用包",
			Title:   "示例托管页",
			Summary: "只画公共外壳。",
			Tabs:    ManagedTabs(),
			Tab:     &tab,
			Loader:  func() { loads++ },
		}
		page.View(c, func(active string) {
			frames++
			if active == VersionsTab {
				SectionCard(c, "远端版本", func() { ui.Text(c, "官方稳定版") })
				return
			}
			SectionCard(c, "本机状态", func() { ui.Text(c, "当前用户") })
		})
	})
	frame := visualFrame(t, d)
	var console, versions gfx.Rect
	names := map[string]int{}
	for _, hit := range frame.Hits {
		switch hit.Label {
		case "控制台", VersionsTab:
			names[hit.Label]++
			if hit.Label == "控制台" {
				console = hit.Bounds
			} else {
				versions = hit.Bounds
			}
		}
	}
	if names["控制台"] != 1 || names[VersionsTab] != 1 {
		t.Fatalf("页头标签不止一份：控制台 %d，版本管理 %d", names["控制台"], names[VersionsTab])
	}
	if versions.Y != console.Y || versions.X < console.X+console.Width || versions.Y >= 48 {
		t.Fatalf("标签没有贴在页头右上角同一行：控制台=%v 版本管理=%v", console, versions)
	}
	if versions.X+versions.Width < console.X+console.Width {
		t.Fatalf("版本管理不在最右：控制台=%v 版本管理=%v", console, versions)
	}
	visualLabel(t, frame, "本机状态")
	visualLabel(t, frame, "Windows 应用包")
	visualLabel(t, frame, "示例托管页")
	for _, label := range frame.Labels {
		if label.Value == "远端版本" || label.Value == "官方稳定版" {
			t.Fatalf("控制台标签画出了版本内容：%s", label.Value)
		}
	}
	if loads != 0 {
		t.Fatalf("打开控制台就请求了远程 %d 次", loads)
	}
	if err := d.Click(versions.X+versions.Width/2, versions.Y+versions.Height/2); err != nil {
		t.Fatal(err)
	}
	frame = visualFrame(t, d)
	visualLabel(t, frame, "远端版本")
	visualLabel(t, frame, "官方稳定版")
	for _, label := range frame.Labels {
		if label.Value == "本机状态" || label.Value == "当前用户" {
			t.Fatalf("切到版本管理后仍留着控制台卡片：%s", label.Value)
		}
	}
	if tab != VersionsTab || loads == 0 {
		t.Fatalf("进版本管理标签没有触发加载器：tab=%q loads=%d", tab, loads)
	}
	if err := d.Click(console.X+console.Width/2, console.Y+console.Height/2); err != nil {
		t.Fatal(err)
	}
	visualFrame(t, d)
	left := loads
	visualFrame(t, d)
	if loads != left {
		t.Fatalf("回到控制台后加载器还在跑：%d → %d", left, loads)
	}
	if tab != "" {
		t.Fatalf("回到控制台没有清掉标签状态：%q", tab)
	}
}

// TestShellWithoutTabs draws no segment at all for a page that has no version
// content, instead of a dead tab (红线：缺席按能力整件不画).
func TestShellWithoutTabs(t *testing.T) {
	var body string
	loads := 0
	d := visualDriver(t, NewShell(), func(c ui.C) {
		page := PageShell{ID: "wheel", Kind: "桌面工具", Title: "快捷轮盘", Summary: "长按右键呼出。"}
		page.View(c, func(active string) {
			body = active
			SectionCard(c, "轮盘状态", func() { ui.Text(c, "未启用") })
		})
	})
	frame := visualFrame(t, d)
	for _, hit := range frame.Hits {
		if hit.Label == "控制台" || hit.Label == VersionsTab {
			t.Fatalf("无版本内容的页硬造了标签：%s", hit.Label)
		}
	}
	visualLabel(t, frame, "轮盘状态")
	visualLabel(t, frame, "快捷轮盘")
	if body != "" || loads != 0 {
		t.Fatalf("单页体不该带标签状态：body=%q loads=%d", body, loads)
	}
}
