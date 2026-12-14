package main

// 托盘菜单自定义（2026-12-12 机主裁定）：右键菜单在「恢复窗口」与「退出归墟」之间
// 插入设置页配好的条目；启动复用轮盘的 wheelAppCatalog 与 procexec 路子。

import (
	"fmt"

	"guixu/internal/spec"

	"github.com/vivaui/viva/app"

	"guixu/internal/ui"
)

// buildTrayMenu 拼托盘右键菜单：固定首尾，自定义条目夹中间。
// 启动走后台——UWP 目录项可能查包数秒，不许卡事件循环；失败经 note 回设置页话术。
// trayGlyph 给自研功能条目在原生菜单里带上象形图标。viva 的 Windows 托盘菜单
// 是纯文本 AppendMenuW，装不下位图——emoji 是唯一通道，选型逐一对齐
// internal/ui/logos 里各家美术的形（地球/Wi-Fi/秒表/气泡/双向箭头/显示器）。
// 本机 EXE 条目留给系统观感，不加。
var trayGlyph = map[string]string{
	spec.FeaturePublicIP:  "🌐 ",
	spec.FeatureWiFi:      "📶 ",
	spec.FeatureSpeedtest: "⏱ ",
	spec.FeatureWechat:    "💬 ",
	spec.FeatureFileshare: "🔄 ",
	spec.FeatureSysInfo:   "🖥 ",
}

func trayTitle(e ui.TrayEntry) string {
	return trayGlyph[e.Feature] + e.Label
}

func buildTrayMenu(entries []ui.TrayEntry, restore, quit func(), launch func(ui.TrayEntry) error, note func(string)) []app.MenuItem {
	items := []app.MenuItem{
		{ID: "restore", Title: "恢复窗口", OnSelect: restore},
		{ID: "sep-top", Separator: true},
	}
	for i, e := range entries {
		e := e
		items = append(items, app.MenuItem{ID: fmt.Sprintf("tray-%d", i), Title: trayTitle(e), OnSelect: func() {
			go func() {
				if err := launch(e); err != nil {
					note(e.Label + "：启动失败——" + err.Error())
				}
			}()
		}})
	}
	return append(items,
		app.MenuItem{ID: "sep-bottom", Separator: true},
		app.MenuItem{ID: "quit", Title: "退出归墟", OnSelect: quit})
}

// trayMenuIntegration 把托盘与设置页接起来：目录注入、选文件注入，
// 并返回托盘右键菜单的现读构造函数。目录现场懒建一次（注册表与磁盘探测，不该每帧跑）。
// post 把话术投回事件循环线程（viva 的 Invalidator 实现了 Post；投不回去就就地执行）。
func trayMenuIntegration(p *ui.SettingsPanel, post func(func()), restore, quit func()) func() []app.MenuItem {
	var apps []wheelApp
	catalog := func() []wheelApp {
		if apps == nil {
			apps = wheelAppCatalog(p.Root())
		}
		return apps
	}
	p.TrayCatalog = func() []ui.TrayChoice {
		list := catalog()
		out := make([]ui.TrayChoice, 0, len(list))
		for _, a := range list {
			out = append(out, ui.TrayChoice{ID: a.ID, Label: a.Label})
		}
		return out
	}
	p.OnPickExe = func() (string, error) {
		files, err := app.OpenFiles(app.OpenFileOptions{Title: "选择托盘启动程序", Filters: []app.FileFilter{{Name: "Windows 应用程序", Pattern: "*.exe"}}})
		if err != nil {
			return "", err
		}
		if len(files) != 1 {
			return "", nil // 取消不算错，也不添条目
		}
		return files[0], nil
	}
	launch := func(e ui.TrayEntry) error {
		if e.Feature == "" {
			return startWheelExe(e.Path)
		}
		for _, a := range catalog() {
			if a.ID == e.Feature {
				return a.launch()
			}
		}
		return fmt.Errorf("归墟应用 %q 不在目录里，去设置 → 托盘菜单重选", e.Feature)
	}
	return func() []app.MenuItem {
		entries, err := ui.LoadTrayEntries(p.Root())
		if err != nil {
			entries = nil
			post(func() { p.TrayNote = "托盘菜单配置读不了：" + err.Error() })
		}
		return buildTrayMenu(entries, restore, quit, launch, func(msg string) {
			post(func() { p.TrayNote = msg })
		})
	}
}
