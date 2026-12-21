package main

import (
	"context"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	gx "guixu/internal/ui"
)

// newWslReadinessView is the hanxi-style 就绪检测 pane: overview chips and WSL
// body actions in one control card, then the streaming-per-row readiness list.
// Installing an official distro moved to the 添加实例 pane.
func newWslReadinessView(inv *app.Invalidator) func(ui.C) {
	report := lifecycleReadiness(lifecycleRun, lifecycleLocationReport)
	var releases, apply ipJob[string]
	var band ipJob[wslFacts]
	var pending lifecycleAction
	started, bandStarted := false, false
	return func(c ui.C) {
		if !started {
			started = true
			report.start(inv.Invalidate)
		}
		if !bandStarted {
			bandStarted = true
			band.start(inv.Invalidate, wslFactsTimeout, wslReadFacts)
		}
		band.poll()
		checking := report.poll()
		releases.poll()
		apply.poll()
		busy := apply.done != nil || checking || releases.done != nil || pending.kind != ""

		managementSection(c, "就绪检测", func() {
			wslFactsBody(c, &band, func() {
				band.start(inv.Invalidate, wslFactsTimeout, wslReadFacts)
			})
			ui.Divider(c).FillWidth()
			ui.Wrap(c, "安装或更新 WSL 本体。系统变更前会先弹出确认；不会自动重启 Windows。").Muted().FontSize(12)
			ui.Flow(c.Key("actions")).FillWidth().Gap(6).Children(func() {
				if gx.Button(c.Key("安装 WSL 本体"), "安装 WSL 本体", gx.ButtonToolbar).Disabled(busy).Clicked() {
					pending = lifecycleAction{kind: "安装 WSL 本体"}
				}
				for _, label := range []string{"更新 WSL", "从 Web 更新", "新发行版默认使用 WSL 2"} {
					if gx.Button(c.Key(label), label, gx.ButtonToolbar).Outline().Disabled(busy).Clicked() {
						pending = lifecycleAction{kind: label}
					}
				}
				if gx.Button(c.Key("releases"), "联网查看微软近期版本", gx.ButtonToolbar).Outline().Disabled(busy).Clicked() {
					releases.start(inv.Invalidate, 20*time.Second, lifecycleReleases)
				}
			})
			if releases.status != "" {
				wslStatusBadge(c, releases.status)
				if strings.HasPrefix(releases.status, "失败") {
					ui.Wrap(c, releases.status).Color(c.Theme().Danger)
				}
			}
			if releases.value != "" {
				wslSoftBox(c.Key("releases-value"), func(c ui.C) {
					ui.Wrap(c, releases.value).FontSize(12)
				})
			}
			if pending.kind != "" {
				detail := ""
				switch pending.kind {
				case "安装 WSL 本体":
					detail = "安装系统组件和虚拟机平台，不附带发行版。可能需要管理员权限和重启；不会主动重启。"
				case "更新 WSL":
					detail = "通过默认通道下载并更新系统 WSL 本体。"
				case "从 Web 更新":
					detail = "通过 Web 通道下载并更新系统 WSL 本体。"
				case "新发行版默认使用 WSL 2":
					detail = "更改当前用户的新发行版默认版本，不转换已有发行版。"
				}
				wslCallout(c.Key("confirm"), wslToneWarning, func(c ui.C) {
					ui.Text(c, pending.kind).Bold()
					if detail != "" {
						ui.Wrap(c, detail).FontSize(12)
					}
					ui.Flow(c.Key("actions")).Gap(6).Children(func() {
						if gx.Button(c.Key("cancel"), "取消", gx.ButtonToolbar).Outline().Clicked() {
							pending = lifecycleAction{}
						}
						if gx.Button(c.Key("confirm"), "确认执行", gx.ButtonToolbar).Clicked() {
							a := pending
							pending = lifecycleAction{}
							for i := range report {
								report[i].job = ipJob[string]{status: "系统变更后请重新检查。"}
							}
							apply.start(inv.Invalidate, 2*time.Hour, func(ctx context.Context) (string, error) {
								return guardWSLSystemChange(func() (string, error) { return a.execute(ctx) })
							})
						}
					})
				})
			}
			if apply.status != "" || apply.value != "" {
				wslResultBox(c.Key("apply"), apply.status, apply.value)
			}
		})

		managementSection(c, "逐项体检", func() {
			ui.Row(c.Key("head")).FillWidth().Items(ui.Center).Gap(8).Children(func() {
				if checking {
					gx.Badge(c, "正在检查…", gx.BadgeNeutral)
				}
				ui.Spacer(c).Grow(1)
				if gx.Button(c.Key("local"), "检查 / 刷新本机", gx.ButtonToolbar).Outline().Disabled(busy).Clicked() {
					report.start(inv.Invalidate)
				}
			})
			ui.Wrap(c, "只读检查 Windows 构建、虚拟化、待重启标记、WSL 版本及各发行版的状态和实际位置。").Muted().FontSize(12)
			ui.Column(c.Key("check-list")).FillWidth().Children(func() {
				for i, row := range report {
					if i > 0 {
						ui.Divider(c).FillWidth()
					}
					wslCheckRow(c, row)
				}
			})
		})
	}
}

// wslCheckRow draws one readiness row like hanxi's check-list: status chip,
// label, short value as a mono chip, with long output and failure text below.
func wslCheckRow(c ui.C, row lifecycleCheck) {
	status := row.job.status
	label, tone := status, gx.BadgeNeutral
	note := ""
	switch {
	case status == "" || status == "未检查":
		label = "未检查"
	case row.job.done != nil || status == "正在执行…":
		label = "检查中…"
	case status == "已完成":
		label = "已读取"
	case strings.HasPrefix(status, "失败"):
		label, tone = "失败", gx.BadgeDanger
	case strings.HasPrefix(status, "已取消"):
		label = "已取消"
	default:
		label, note = "待复查", status
	}
	value := strings.TrimSpace(row.job.value)
	inline := value != "" && !strings.Contains(value, "\n") && len([]rune(value)) <= 24
	k := c.Key("check:" + row.label)
	ui.Column(k).FillWidth().Gap(2).PadY(6).Children(func() {
		ui.Row(k.Key("main")).FillWidth().Items(ui.Center).Gap(8).Children(func() {
			gx.Badge(k, label, tone)
			ui.Text(k, row.label).Bold().Grow(1).Shrink(1).Ellipsis()
			if inline {
				gx.Badge(k, value, gx.BadgeNeutral).Mono()
			}
		})
		if value != "" && !inline {
			ui.Wrap(k, value).FontSize(12).Muted()
		}
		if note != "" {
			ui.Wrap(k, note).FontSize(12).Muted()
		}
		if strings.HasPrefix(status, "失败") {
			ui.Wrap(k, status).FontSize(12).Color(c.Theme().Danger)
		}
	})
}
