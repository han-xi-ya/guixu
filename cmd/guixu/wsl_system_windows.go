package main

import (
	"errors"
	"sync"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"guixu/internal/platform/windows/procexec"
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
		ui.Text(c, "WSL 系统维护").Bold()
		ui.Wrap(c, "功能开关影响整台电脑。本体卸载与发行版注销不同；归墟不会替你重启 Windows。").Muted()
		if ui.Button(c.Key("power"), "打开 Windows 电源设置").Outline().Clicked() {
			if err := procexec.OpenShell("ms-settings:power"); err != nil {
				feedback = err.Error()
			} else {
				feedback = "已请求打开电源设置。"
			}
		}
		if feedback != "" {
			ui.Wrap(c, feedback)
		}
		features(c.Key("features"))
		removal(c.Key("removal"))
	}
}
