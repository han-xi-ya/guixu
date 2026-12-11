package main

import (
	"context"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

func newWslFeaturesView(inv *app.Invalidator) func(ui.C) {
	var job ipJob[string]
	var pending string
	return func(c ui.C) {
		job.poll()
		managementSection(c, "Windows 可选功能", func() {
			ui.Wrap(c, "仅管理虚拟机平台与 WSL 可选功能，不关闭整个 Hyper-V。请以管理员身份运行以使用 DISM；不会弹出提权请求，也不会自动重启。")
			busy := job.done != nil || pending != ""
			if ui.Button(c.Key("status"), "查询功能状态").Disabled(busy).Clicked() {
				job.start(inv.Invalidate, time.Minute, func(ctx context.Context) (string, error) {
					s, err := featureStates(ctx, lifecycleRun)
					if err != nil {
						return "", err
					}
					return describeFeatureStates(s), nil
				})
			}
			for _, action := range []string{"启用", "禁用"} {
				if ui.Button(c.Key(action), action+"两项功能").Disabled(busy).Clicked() {
					pending = action
				}
			}
			if pending != "" {
				ui.Wrap(c, "确认"+pending+"这两项系统功能？保存工作后请按需自行重启。禁用会影响 WSL 及依赖虚拟机平台的应用；请确保其他用户也已停止使用。操作前将检查当前用户的实例。")
				if ui.Button(c.Key("confirm"), "确认"+pending).Clicked() {
					enable := pending == "启用"
					pending = ""
					job.start(inv.Invalidate, 15*time.Minute, func(ctx context.Context) (string, error) {
						return guardWSLSystemChange(func() (string, error) {
							return changeFeatureStates(ctx, lifecycleRun, enable)
						})
					})
				}
				if ui.Button(c.Key("cancel"), "取消").Clicked() {
					pending = ""
				}
			}
			if job.status != "" {
				ui.Wrap(c, job.status)
			}
			if job.value != "" {
				ui.Wrap(c, job.value)
			}
		})
	}
}
