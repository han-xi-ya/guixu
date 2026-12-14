package main

// 托盘菜单自定义（2026-12-12 机主裁定）：右键菜单在「恢复窗口」与「退出归墟」之间
// 插入设置页配好的条目；启动复用轮盘的 wheelAppCatalog 与 procexec 路子。

import (
	"fmt"

	"github.com/vivaui/viva/app"

	"guixu/internal/ui"
)

// trayMenuHost 把托盘与设置页接起来：目录注入、选文件注入，并备好
// popup（自绘带 logo 位图的 Win32 菜单）与 buildTrayMenu（纯文本降级）。
// 目录现场懒建一次（注册表与磁盘探测，不该每帧跑）。
// post 把话术投回事件循环线程（viva 的 Invalidator 实现了 Post；投不回去就就地执行）。
type trayMenuHost struct {
	p       *ui.SettingsPanel
	post    func(func())
	restore func()
	quit    func()
	launch  func(ui.TrayEntry) error
	note    func(string)
	tokens  func() uiTheme
}

func newTrayMenuHost(p *ui.SettingsPanel, post func(func()), restore, quit func(), tokens func() uiTheme) *trayMenuHost {
	h := &trayMenuHost{p: p, post: post, restore: restore, quit: quit, tokens: tokens}
	h.wire()
	return h
}

// popup 弹自绘托盘菜单（非阻塞：traymenu 自带线程与消息环）。
func (h *trayMenuHost) popup() {
	t := uiTheme{}
	if h.tokens != nil {
		t = h.tokens()
	}
	showGuixuTrayMenu(h.p, h.post, h.restore, h.quit, h.launch, h.note, tokensFrom(t))
}

func (h *trayMenuHost) wire() {
	p, post := h.p, h.post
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
	h.launch = launch
	h.note = func(msg string) { post(func() { p.TrayNote = msg }) }
}
