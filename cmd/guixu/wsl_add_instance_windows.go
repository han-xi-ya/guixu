package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"guixu/internal/dataroot"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	gx "guixu/internal/ui"
)

var (
	wslAddSources = []string{"官方商店", "tar 导入", "VHDX 导入"}
	wslTarFormats = []string{"tar", "tar.gz"}
)

// newWslAddInstanceView is hanxi's 添加实例 pane: the official store list plus
// the local tar/tar.gz and existing VHDX import sources under one source switch.
func newWslAddInstanceView(inv *app.Invalidator, markInstancesDirty func()) func(ui.C) {
	source := wslAddSources[0]

	// Official store state (same install-base preference the old readiness card used).
	pref := filepath.Join(dataroot.Root(), "state", "wsl-install-dir")
	saved, loadErr := readInstallBase(pref)
	draft := saved
	var base, dirStatus string
	var online ipJob[[]string]
	var pending lifecycleAction
	var apply ipJob[string]
	storeStarted := false

	// Import state: tar/tar.gz and VHDX share the preview → confirm → job flow.
	tarFormat := wslTarFormats[0]
	tarForm := instancePlan{}
	vhdxForm := instancePlan{op: "导入 VHDX"}
	var pendingImport *instancePlan
	var phrase, msg string
	var paths instancePathPicker
	var job ipJob[string]

	preview := func(form *instancePlan) {
		loc, err := lifecycleLocations()
		if err != nil {
			msg = err.Error()
			return
		}
		if e := form.check(loc); e != nil {
			msg = e.Error()
			return
		}
		snapshot := *form
		pendingImport = &snapshot
		phrase, msg = "", ""
	}
	return func(c ui.C) {
		wasApply := apply.done != nil
		apply.poll()
		if wasApply && apply.done == nil && apply.status == "已完成" && markInstancesDirty != nil {
			markInstancesDirty()
		}
		wasJob := job.done != nil
		job.poll()
		if wasJob && job.done == nil && job.status == "已完成" && markInstancesDirty != nil {
			markInstancesDirty()
		}

		busyAny := pending.kind != "" || pendingImport != nil || apply.done != nil || job.done != nil
		managementSection(c, "添加实例", func() {
			ui.Wrap(c, "从官方商店安装发行版，或把本地 tar / tar.gz 归档、现有 VHDX 发行盘导入为新实例。").Muted().FontSize(12)
			ui.Tabs(c.Key("add-source"), &source, wslAddSources, nil).Line().FillWidth().Disabled(busyAny)

			switch source {
			case wslAddSources[0]:
				storeBusy := apply.done != nil || online.done != nil || pending.kind != ""
				if !storeStarted {
					storeStarted = true
					online.start(inv.Invalidate, time.Minute, lifecycleOnline)
				}
				ui.Divider(c).FillWidth()
				ui.Wrap(c, "官方商店发行版").Bold()
				wslField(c.Key("default-location"), "默认安装基目录", &draft, `D:\WSL`, 0)
				ui.Flow(c.Key("base-actions")).FillWidth().Gap(6).Items(ui.Center).Children(func() {
					if gx.Button(c.Key("save-location"), "保存默认目录", gx.ButtonInline).Outline().Disabled(storeBusy || draft == "").Clicked() {
						if err := saveInstallBase(pref, draft); err != nil {
							dirStatus = err.Error()
						} else {
							saved, loadErr, dirStatus = draft, nil, "默认目录已保存。"
						}
					}
					if gx.Button(c.Key("clear-location"), "清除默认目录", gx.ButtonInline).Outline().Disabled(storeBusy).Clicked() {
						if err := saveInstallBase(pref, ""); err != nil {
							dirStatus = err.Error()
						} else {
							saved, draft, loadErr, dirStatus = "", "", nil, "默认目录已清除。"
						}
					}
				})
				if loadErr != nil {
					ui.Wrap(c, "无法读取默认目录："+loadErr.Error()).FontSize(12).Color(c.Theme().Danger)
				} else if saved != "" {
					ui.Wrap(c, "已保存："+saved).FontSize(12).Muted().Mono()
				}
				wslField(c.Key("location"), "仅本次覆盖目录", &base, "留空使用已保存目录；未设置时使用系统位置", 0)
				ui.Wrap(c, "自定义目录需要 WSL 支持 --location；路径无效时不会改装到系统盘。").FontSize(12).Muted()

				ui.Row(c.Key("online-head")).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					switch {
					case online.done != nil:
						gx.Badge(c, "正在查询在线清单…", gx.BadgeNeutral)
					case online.status == "已完成":
						gx.Badge(c, fmt.Sprintf("%d 个发行版", len(online.value)), gx.BadgeNeutral)
					case strings.HasPrefix(online.status, "失败"):
						gx.Badge(c, "查询失败", gx.BadgeDanger)
					}
					ui.Spacer(c).Grow(1)
					if gx.Button(c.Key("online"), "刷新清单", gx.ButtonToolbar).Outline().Disabled(storeBusy).Clicked() {
						online.start(inv.Invalidate, time.Minute, lifecycleOnline)
					}
				})
				if online.done != nil {
					ui.Wrap(c, "正在向本机 wsl.exe 查询在线清单…").FontSize(12).Muted()
				} else if strings.HasPrefix(online.status, "失败") {
					ui.Wrap(c, online.status).FontSize(12).Color(c.Theme().Danger)
				}
				if online.status == "已完成" && len(online.value) > 0 {
					ui.Column(c.Key("online-list")).FillWidth().Children(func() {
						for i, name := range online.value {
							if i > 0 {
								ui.Divider(c).FillWidth()
							}
							rk := c.Key("store:" + name)
							ui.Row(rk).FillWidth().Items(ui.Center).Gap(8).PadY(4).Children(func() {
								ui.Text(rk, name).Mono().Bold().Grow(1).Ellipsis()
								if gx.Button(rk.Key("install"), "安装", gx.ButtonInline).Outline().Disabled(storeBusy).Clicked() {
									a, err := planInstall(pref, base, name)
									if err != nil {
										dirStatus = "无法安装：" + err.Error()
									} else {
										dirStatus, pending = "", a
									}
								}
							})
						}
					})
				}
				ui.Wrap(c, "下载体量较大多半要几分钟；首次进入发行版需创建 Linux 用户名与密码。").FontSize(12).Muted()
				wslFeedbackLine(c, dirStatus)
				if pending.kind == "安装发行版" {
					location := pending.base
					if location == "" {
						location = "系统默认位置（通常在 C 盘）"
					}
					detail := "下载并注册 " + pending.id + "；安装位置：" + location + "。会占用磁盘，不启动 Linux。"
					wslCallout(c.Key("store-confirm"), wslToneWarning, func(c ui.C) {
						ui.Text(c, "安装发行版："+pending.id).Bold()
						ui.Wrap(c, detail).FontSize(12)
						ui.Flow(c.Key("actions")).Gap(6).Children(func() {
							if gx.Button(c.Key("cancel"), "取消", gx.ButtonToolbar).Outline().Clicked() {
								pending = lifecycleAction{}
							}
							if gx.Button(c.Key("confirm"), "确认执行", gx.ButtonToolbar).Clicked() {
								a := pending
								base, pending = "", lifecycleAction{}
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

			case wslAddSources[1]:
				importBusy := job.done != nil || pendingImport != nil || paths.busy
				tarForm.op = "导入 " + tarFormat
				ui.Divider(c).FillWidth()
				ui.Wrap(c, "本地 tar / tar.gz 归档").Bold()
				ui.Wrap(c, "导入 = wsl --import：把本工具导出产物或可信 rootfs 解包落成新增实例（免 UAC）。").Muted().FontSize(12)
				ui.Row(c.Key("tar-format-row")).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Text(c, "归档格式").FontSize(12).Muted()
					ui.Choice(c.Key("tar-format"), &tarFormat, wslTarFormats, nil).Disabled(importBusy)
				})
				wslField(c.Key("tar-new"), "新实例名", &tarForm.newName, "Ubuntu-copy", 0)
				wslField(c.Key("tar-dir"), "目标目录（必须不存在）", &tarForm.dir, `D:\WSL\Ubuntu-copy`, 0)
				wslField(c.Key("tar-file"), "归档完整路径", &tarForm.file, `D:\Backup\ubuntu.tar`, 0)
				ui.Flow(c.Key("tar-pick")).FillWidth().Gap(6).Children(func() {
					paths.buttons(c, inv, &tarForm, importBusy, &msg)
				})
				if gx.Button(c.Key("tar-preview"), "预览操作", gx.ButtonToolbar).Disabled(importBusy || tarForm.newName == "" || tarForm.file == "").Clicked() {
					preview(&tarForm)
				}

			default:
				importBusy := job.done != nil || pendingImport != nil || paths.busy
				ui.Divider(c).FillWidth()
				ui.Wrap(c, "现有 VHDX 发行盘").Bold()
				ui.Wrap(c, "把现成的 ext4 发行盘（如瘦身备份盘或其他机器的 ext4.vhdx）导入为新实例（免 UAC）。").Muted().FontSize(12)
				wslField(c.Key("vhdx-new"), "新实例名", &vhdxForm.newName, "Ubuntu-vhdx", 0)
				wslField(c.Key("vhdx-dir"), "目标目录（必须不存在）", &vhdxForm.dir, `D:\WSL\Ubuntu-vhdx`, 0)
				wslField(c.Key("vhdx-file"), "VHDX 盘路径", &vhdxForm.file, `D:\Backup\ext4.vhdx`, 0)
				ui.Flow(c.Key("vhdx-pick")).FillWidth().Gap(6).Children(func() {
					paths.buttons(c, inv, &vhdxForm, importBusy, &msg)
				})
				if gx.Button(c.Key("vhdx-preview"), "预览操作", gx.ButtonToolbar).Disabled(importBusy || vhdxForm.newName == "" || vhdxForm.file == "").Clicked() {
					preview(&vhdxForm)
				}
			}
			if msg != "" {
				ui.Wrap(c, msg).FontSize(12).Color(c.Theme().Danger)
			}
		})

		if pendingImport != nil {
			p := *pendingImport
			managementSection(c, "执行前确认", func() {
				switch wslPlanConfirm(c, p, &phrase) {
				case wslPlanCancel:
					pendingImport = nil
				case wslPlanExecute:
					pendingImport = nil
					job.start(inv.Invalidate, 24*time.Hour, func(ctx context.Context) (string, error) {
						return p.execute(ctx)
					})
				}
			})
		}
		if job.status != "" || job.value != "" {
			tone := wslToneNeutral
			switch {
			case strings.HasPrefix(job.status, "失败"):
				tone = wslToneDanger
			case job.status == "已完成":
				tone = wslToneAccent
			}
			wslCallout(c.Key("import-job"), tone, func(c ui.C) {
				if job.status != "" {
					switch {
					case job.status == "正在执行…":
						gx.Badge(c, "任务进行中", gx.BadgeWarning)
					case job.status == "已完成":
						gx.Badge(c, "已完成", gx.BadgeAccent)
					case strings.HasPrefix(job.status, "失败"):
						gx.Badge(c, "失败", gx.BadgeDanger)
					default:
						wslStatusBadge(c, job.status)
					}
				}
				if strings.HasPrefix(job.status, "失败") {
					ui.Wrap(c, job.status).FontSize(12).Color(c.Theme().Danger)
				}
				if job.value != "" {
					ui.Wrap(c, job.value).FontSize(12)
				}
				if job.cancel != nil && gx.Button(c.Key("stop"), "请求取消", gx.ButtonToolbar).Outline().Clicked() {
					job.cancel()
				}
			})
		}
	}
}
