package main

import (
	"errors"
	"sync"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"guixu/internal/platform/windows/procexec"
	gx "guixu/internal/ui"
)

var wslSystemMutation sync.Mutex

func guardWSLSystemChange(change func() (string, error)) (string, error) {
	if !wslSystemMutation.TryLock() {
		return "", errors.New("另一项 WSL 系统变更正在执行；未执行本次请求")
	}
	defer wslSystemMutation.Unlock()
	return change()
}

func newWslSystemView(inv *app.Invalidator) func(ui.C) {
	features, removal := newWslFeaturesView(inv), newWslRemovalView(inv)
	var feedback string
	return func(c ui.C) {
		managementSection(c, "WSL 系统维护", func() {
			ui.Wrap(c, "功能开关影响整台电脑。本体卸载与发行版注销不同；归墟不会替你重启 Windows。").Muted().FontSize(12)
			if gx.Button(c.Key("power"), "打开 Windows 电源设置", gx.ButtonToolbar).Outline().Clicked() {
				if err := procexec.OpenShell("ms-settings:power"); err != nil {
					feedback = err.Error()
				} else {
					feedback = "已请求打开电源设置。"
				}
			}
			wslFeedbackLine(c, feedback)
		})
		features(c.Key("features"))
		removal(c.Key("removal"))
	}
}
