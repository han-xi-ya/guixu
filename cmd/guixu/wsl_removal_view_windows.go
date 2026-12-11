package main

import (
	"context"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

func newWslRemovalView(inv *app.Invalidator) func(ui.C) {
	var preview ipJob[removalPackage]
	var apply ipJob[string]
	var confirming bool
	return func(c ui.C) {
		preview.poll()
		apply.poll()
		managementSection(c, "卸载 WSL 本体", func() {
			ui.Wrap(c, "仅卸载已验证的本机 MSI 或当前用户 MSIX；不会注销发行版、删除数据目录、强制停止实例或关闭 Windows 功能。卸载后发行版可能暂时无法启动。")
			busy := preview.done != nil || apply.done != nil
			if ui.Button(c.Key("preview"), "预览本体卸载").Disabled(busy || confirming).Clicked() {
				apply.status, apply.value = "", ""
				preview.start(inv.Invalidate, time.Minute, func(ctx context.Context) (removalPackage, error) { return removalPreview(ctx, lifecycleRun) })
			}
			if preview.status != "" {
				ui.Wrap(c, preview.status)
			}
			p := preview.value
			if p.ID != "" {
				ui.Wrap(c, p.Kind+" · "+p.Name+" · "+p.Version+"\n"+p.ID)
				if !confirming {
					if ui.Button(c.Key("ask"), "卸载此本体…").Outline().Clicked() {
						confirming = true
					}
				} else {
					ui.Wrap(c, "确认卸载上方精确标识的 WSL 本体？执行前会重新核对本体与运行状态。").Bold().Color(c.Theme().Danger)
					if ui.Button(c.Key("cancel"), "取消").Clicked() {
						confirming = false
					}
					if ui.Button(c.Key("confirm"), "确认卸载此 WSL 本体").Outline().Clicked() {
						confirming = false
						preview.value, preview.status = removalPackage{}, ""
						apply.start(inv.Invalidate, 10*time.Minute, func(ctx context.Context) (string, error) { return removalApply(ctx, lifecycleRun, p) })
					}
				}
			}
			if apply.status != "" {
				ui.Wrap(c, apply.status)
			}
			if apply.value != "" {
				ui.Wrap(c, apply.value)
			}
		})
	}
}
