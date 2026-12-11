package main

import (
	"context"
	"path/filepath"
	"time"

	"guixu/internal/dataroot"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

func newWslLifecycleView(inv *app.Invalidator) func(ui.C) {
	report := lifecycleReadiness(lifecycleRun, lifecycleLocationReport)
	var releases, apply ipJob[string]
	var online ipJob[[]string]
	var pending lifecycleAction
	var selected, base string
	pref := filepath.Join(dataroot.Root(), "state", "wsl-install-dir")
	saved, loadErr := readInstallBase(pref)
	draft := saved
	var dirStatus string
	return func(c ui.C) {
		checking := report.poll()
		releases.poll()
		online.poll()
		apply.poll()
		busy := apply.done != nil || checking || releases.done != nil || online.done != nil || pending.kind != ""
		managementSection(c, "安装准备与本机状态", func() {
			ui.Wrap(c, "只读检查 Windows 构建、虚拟化、待重启标记、WSL 版本及各发行版的状态和实际位置。WSL 2 需要虚拟机平台与硬件虚拟化；若系统组件等待重启，请先保存工作并自行重启。")
			if ui.Button(c.Key("local"), "检查 / 刷新本机").Disabled(busy).Clicked() {
				report.start(inv.Invalidate)
			}
			for _, row := range report {
				ui.Wrap(c, row.label+"："+row.job.status)
				if row.job.value != "" {
					ui.Wrap(c, row.job.value)
				}
			}
		})
		managementSection(c, "本体版本与更新", func() {
			if ui.Button(c.Key("releases"), "联网查看微软近期版本").Disabled(busy).Clicked() {
				releases.start(inv.Invalidate, 20*time.Second, lifecycleReleases)
			}
			if releases.status != "" {
				ui.Wrap(c, releases.status)
			}
			if releases.value != "" {
				ui.Wrap(c, releases.value)
			}
			for _, label := range []string{"安装 WSL 本体", "更新 WSL", "从 Web 更新", "新发行版默认使用 WSL 2"} {
				if ui.Button(c.Key(label), label+"…").Disabled(busy).Clicked() {
					pending = lifecycleAction{kind: label}
				}
			}
		})
		managementSection(c, "安装官方发行版", func() {
			if ui.Button(c.Key("online"), "联网加载发行版清单").Disabled(busy).Clicked() {
				selected = ""
				online.start(inv.Invalidate, time.Minute, lifecycleOnline)
			}
			if online.status != "" {
				ui.Wrap(c, online.status)
			}
			for _, name := range online.value {
				if ui.Button(c.Key(name), name).Outline().Disabled(busy || selected == name).Clicked() {
					selected = name
				}
			}
			ui.Wrap(c, "所选发行版："+selected)
			ui.TextField(c.Key("default-location"), &draft, "默认安装基目录", `D:\WSL`)
			if ui.Button(c.Key("save-location"), "保存默认目录").Disabled(busy || draft == "").Clicked() {
				if err := saveInstallBase(pref, draft); err != nil {
					dirStatus = err.Error()
				} else {
					saved, loadErr, dirStatus = draft, nil, "默认目录已保存。"
				}
			}
			if ui.Button(c.Key("clear-location"), "清除默认目录").Disabled(busy).Clicked() {
				if err := saveInstallBase(pref, ""); err != nil {
					dirStatus = err.Error()
				} else {
					saved, draft, loadErr, dirStatus = "", "", nil, "默认目录已清除。"
				}
			}
			if loadErr != nil {
				ui.Wrap(c, "无法读取默认目录："+loadErr.Error())
			} else if saved != "" {
				ui.Wrap(c, "已保存："+saved)
			}
			ui.TextField(c.Key("location"), &base, "仅本次覆盖目录", "留空使用已保存目录；未设置时使用系统位置")
			ui.Wrap(c, "自定义目录需要 WSL 支持 --location；路径无效时不会改装到系统盘。")
			if dirStatus != "" {
				ui.Wrap(c, dirStatus)
			}
			if ui.Button(c.Key("install-distro"), "检查安装意图…").Disabled(busy || selected == "").Clicked() {
				a, err := planInstall(pref, base, selected)
				if err != nil {
					dirStatus = "无法安装：" + err.Error()
				} else {
					dirStatus, pending = "", a
				}
			}
		})
		if pending.kind != "" {
			managementSection(c, "确认系统变更", func() {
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
				case "安装发行版":
					location := pending.base
					if location == "" {
						location = "系统默认位置（通常在 C 盘）"
					}
					detail = "下载并注册 " + pending.id + "；安装位置：" + location + "。会占用磁盘，不启动 Linux。"
				}
				ui.Wrap(c, pending.kind+"："+detail)
				if ui.Button(c.Key("cancel"), "取消").Clicked() {
					pending = lifecycleAction{}
				} else if ui.Button(c.Key("confirm"), "确认执行").Clicked() {
					a := pending
					if a.kind == "安装发行版" {
						base = ""
					}
					pending = lifecycleAction{}
					for i := range report {
						report[i].job = ipJob[string]{status: "系统变更后请重新检查。"}
					}
					apply.start(inv.Invalidate, 2*time.Hour, func(ctx context.Context) (string, error) {
						return guardWSLSystemChange(func() (string, error) { return a.execute(ctx) })
					})
				}
			})
		}
		if apply.status != "" {
			ui.Wrap(c, apply.status)
		}
		if apply.value != "" {
			ui.Wrap(c, apply.value)
		}
	}
}
