package main

import (
	"context"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	gx "guixu/internal/ui"
)

func newWslFeaturesView(inv *app.Invalidator) func(ui.C) {
	var job ipJob[string]
	var pending string
	return func(c ui.C) {
		job.poll()
		managementSection(c, "Windows 可选功能", func() {
			ui.Wrap(c, "仅管理虚拟机平台与 WSL 可选功能，不关闭整个 Hyper-V。请以管理员身份运行以使用 DISM；不会弹出提权请求，也不会自动重启。").Muted().FontSize(12)
			busy := job.done != nil || pending != ""
			ui.Flow(c.Key("actions")).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				if gx.Button(c.Key("status"), "查询功能状态", gx.ButtonToolbar).Outline().Disabled(busy).Clicked() {
					job.start(inv.Invalidate, time.Minute, func(ctx context.Context) (string, error) {
						s, err := featureStates(ctx, lifecycleRun)
						if err != nil {
							return "", err
						}
						return describeFeatureStates(s), nil
					})
				}
				if gx.Button(c.Key("启用"), "启用两项功能", gx.ButtonToolbar).Outline().Disabled(busy).Clicked() {
					pending = "启用"
				}
				if gx.Button(c.Key("禁用"), "禁用两项功能", gx.ButtonToolbar).DestructiveOutline().Disabled(busy).Clicked() {
					pending = "禁用"
				}
			})
			if pending != "" {
				wslCallout(c.Key("confirm"), wslToneWarning, func(c ui.C) {
					ui.Wrap(c, "确认"+pending+"这两项系统功能？保存工作后请按需自行重启。禁用会影响 WSL 及依赖虚拟机平台的应用；请确保其他用户也已停止使用。操作前将检查当前用户的实例。")
					ui.Flow(c.Key("btns")).Gap(6).Children(func() {
						if gx.Button(c.Key("confirm"), "确认"+pending, gx.ButtonToolbar).DestructiveOutline().Clicked() {
							enable := pending == "启用"
							pending = ""
							job.start(inv.Invalidate, 15*time.Minute, func(ctx context.Context) (string, error) {
								return guardWSLSystemChange(func() (string, error) {
									return changeFeatureStates(ctx, lifecycleRun, enable)
								})
							})
						}
						if gx.Button(c.Key("cancel"), "取消", gx.ButtonToolbar).Outline().Clicked() {
							pending = ""
						}
					})
				})
			}
			if job.status != "" && job.status != "已完成" {
				if strings.HasPrefix(job.status, "失败") {
					ui.Wrap(c, job.status).Color(c.Theme().Danger)
				} else {
					wslStatusBadge(c, job.status)
				}
			}
			if job.value != "" {
				wslSoftBox(c.Key("states"), func(c ui.C) {
					for _, line := range strings.Split(job.value, "\n") {
						ui.Wrap(c, line).FontSize(12).Mono()
					}
				})
			}
		})
	}
}
