package main

import (
	"context"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	gx "guixu/internal/ui"
)

func newWslRemovalView(inv *app.Invalidator) func(ui.C) {
	var preview ipJob[removalPackage]
	var apply ipJob[string]
	var confirming bool
	return func(c ui.C) {
		preview.poll()
		apply.poll()
		managementSection(c, "卸载 WSL 本体", func() {
			ui.Wrap(c, "仅卸载已验证的本机 MSI 或当前用户 MSIX；不会注销发行版、删除数据目录、强制停止实例或关闭 Windows 功能。卸载后发行版可能暂时无法启动。").Muted().FontSize(12)
			busy := preview.done != nil || apply.done != nil
			ui.Row(c.Key("head")).FillWidth().Items(ui.Center).Gap(8).Children(func() {
				if preview.done != nil {
					gx.Badge(c, "正在预览…", gx.BadgeNeutral)
				} else if strings.HasPrefix(preview.status, "失败") {
					gx.Badge(c, "预览失败", gx.BadgeDanger)
				}
				ui.Spacer(c).Grow(1)
				if gx.Button(c.Key("preview"), "预览本体卸载", gx.ButtonToolbar).Outline().Disabled(busy || confirming).Clicked() {
					apply.status, apply.value = "", ""
					preview.start(inv.Invalidate, time.Minute, func(ctx context.Context) (removalPackage, error) { return removalPreview(ctx, lifecycleRun) })
				}
			})
			if preview.done == nil && preview.status != "" && preview.status != "已完成" {
				if strings.HasPrefix(preview.status, "失败") {
					ui.Wrap(c, preview.status).Color(c.Theme().Danger)
				} else {
					ui.Wrap(c, preview.status).Muted()
				}
			}
			p := preview.value
			if p.ID != "" {
				wslCallout(c.Key("package"), wslToneNeutral, func(c ui.C) {
					ui.Row(c.Key("head")).FillWidth().Items(ui.Center).Gap(8).Children(func() {
						gx.Badge(c, p.Kind, gx.BadgeNeutral)
						ui.Text(c, p.Name).Bold().Grow(1).Ellipsis()
						gx.Badge(c, p.Version, gx.BadgeNeutral)
					})
					ui.Wrap(c, p.ID).FontSize(12).Muted().Mono()
				})
				if !confirming {
					if gx.Button(c.Key("ask"), "卸载此本体…", gx.ButtonToolbar).DestructiveOutline().Clicked() {
						confirming = true
					}
				} else {
					wslCallout(c.Key("confirm-box"), wslToneDanger, func(c ui.C) {
						ui.Wrap(c, "确认卸载上方精确标识的 WSL 本体？执行前会重新核对本体与运行状态。").Bold()
						ui.Flow(c.Key("actions")).Gap(6).Children(func() {
							if gx.Button(c.Key("confirm"), "确认卸载此 WSL 本体", gx.ButtonToolbar).DestructiveOutline().Clicked() {
								confirming = false
								preview.value, preview.status = removalPackage{}, ""
								apply.start(inv.Invalidate, 10*time.Minute, func(ctx context.Context) (string, error) { return removalApply(ctx, lifecycleRun, p) })
							}
							if gx.Button(c.Key("cancel"), "取消", gx.ButtonToolbar).Outline().Clicked() {
								confirming = false
							}
						})
					})
				}
			}
			if apply.status != "" || apply.value != "" {
				tone := wslToneNeutral
				switch {
				case strings.HasPrefix(apply.status, "失败"):
					tone = wslToneDanger
				case apply.status == "已完成":
					tone = wslToneAccent
				}
				wslCallout(c.Key("result"), tone, func(c ui.C) {
					wslResultBox(c, apply.status, apply.value)
				})
			}
		})
	}
}
