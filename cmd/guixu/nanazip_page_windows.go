package main

import (
	"context"
	"fmt"
	gui "guixu/internal/ui"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	ui "github.com/vivaui/viva/ui"
)

func nanaPage(inv *vivaapp.Invalidator, p windowsPackage) func(ui.C) {
	return nanaPageWithLauncher(inv, p, queryWindowsPackage, launchPackageInExplorer)
}

func nanaPageWithLauncher(inv *vivaapp.Invalidator, p windowsPackage, query func(context.Context, windowsPackage) (packageSnapshot, error), launch func(string) error) func(ui.C) {
	var activation ipJob[string]
	var state ipJob[packageSnapshot]
	var releases ipJob[[]nanaRelease]
	var op ipJob[string]
	var cache ipJob[string]
	var transfer *gui.DownloadProgress
	var transferVersion string
	var pending nanaRelease
	confirm, feedback := "", ""
	var local ipJob[[]nanaLocalBundle]
	var deleteVersion string
	var tab string // 右上角标签：空为控制台，否则为版本管理。
	page := 0
	refresh := func() {
		confirm = ""
		state.start(inv.Invalidate, 20*time.Second, func(ctx context.Context) (packageSnapshot, error) { return query(ctx, p) })
	}
	start := func(r nanaRelease, approved bool) {
		before := state.value.Version
		confirm, feedback = "", ""
		op.startWithResult(inv.Invalidate, 15*time.Minute, func(ctx context.Context) (string, error) { return nanaDeploy(ctx, p, before, r, approved) })
	}
	return func(c ui.C) {
		activation.poll()
		wasBusy := op.done != nil
		op.poll()
		cacheBusy := cache.done != nil
		cache.poll()
		if cache.done == nil {
			transfer = nil
		}
		local.poll()
		state.poll()
		releases.poll()
		if state.status == "" || wasBusy && op.done == nil {
			refresh()
		}
		busy := activation.done != nil || op.done != nil || state.done != nil || cache.done != nil || deleteVersion != ""
		ready := !busy && state.status == "已完成" && confirm == ""
		current := state.value.Version
		managementPage(c, p.id, "Windows 应用包", p.title, "仅管理当前用户的 NanaZip 稳定版，不影响 Preview。", &managementTabs{
			Tab: &tab,
			// 进版本管理标签即拉本地缓存清单与官方稳定版；拉不动照实说明，不演成功。
			Loader: func() {
				if local.status == "" || cacheBusy && cache.done == nil {
					local.start(inv.Invalidate, 10*time.Second, func(context.Context) ([]nanaLocalBundle, error) { return nanaLocalBundles() })
				}
				if releases.status == "" {
					page = 0
					releases.start(inv.Invalidate, time.Minute, nanaList)
				}
			},
			Lock: func() bool { return confirm != "" || deleteVersion != "" },
		}, func(active string) {
			if active != gui.VersionsTab {
				managementSection(c, "当前用户", func() {
					status := state.status
					tone := gui.BadgeNeutral
					if state.status == "已完成" {
						status = "未安装"
						tone = gui.BadgeWarning
						if current != "" {
							status = "已安装 · " + current
							tone = gui.BadgeAccent
						}
					}
					gui.Badge(c, status, tone)
					target := state.value.launchTarget(p)
					if target != nanaMainTarget {
						target = ""
					}
					if current != "" && target == "" {
						ui.Wrap(c, "已安装，但未找到稳定版主应用入口。").Muted()
					}
					ui.Row(c).Gap(8).Children(func() {
						if gui.Button(c.Key("launch"), "启动", gui.ButtonToolbar).Disabled(target == "" || !ready).Clicked() {
							activation.startWithResult(inv.Invalidate, 15*time.Second, func(ctx context.Context) (string, error) {
								return dispatchPackage(ctx, p, target, query, launch)
							})
						}
						if gui.Button(c.Key("detect"), "重新检测", gui.ButtonToolbar).Ghost().Disabled(busy).Clicked() {
							refresh()
						}
						if gui.Button(c.Key("remove"), "卸载", gui.ButtonToolbar).DestructiveOutline().Disabled(!ready || current == "").Clicked() {
							pending = nanaRelease{}
							confirm = "卸载当前用户的 NanaZip " + current + "？应用数据可能被删除。"
						}
					})
					switch {
					case activation.done != nil:
						ui.Wrap(c, "正在核对应用入口并启动…").Muted()
					case activation.value != "":
						ui.Wrap(c, activation.value)
					case activation.status != "":
						ui.Wrap(c, "启动"+activation.status).Color(c.Theme().Danger)
					}
				})
			}
			if active == gui.VersionsTab {
				managementSection(c, "本地安装包缓存", func() {
					ui.Wrap(c, "此列表来自磁盘，不代表已安装或已验证。").Muted()
					if gui.Button(c.Key("local-refresh"), "刷新缓存列表", gui.ButtonToolbar).Outline().Disabled(busy || local.done != nil || confirm != "").Clicked() {
						local.start(inv.Invalidate, 10*time.Second, func(context.Context) ([]nanaLocalBundle, error) { return nanaLocalBundles() })
					}
					if local.status != "已完成" {
						ui.Wrap(c, local.status)
					} else if len(local.value) == 0 {
						ui.Text(c, "没有本地缓存包")
					}
					for _, r := range local.value {
						k := c.Key("cached:" + r.version)
						ui.Row(k).Gap(8).Children(func() {
							ui.Text(k, r.version)
							if gui.Button(k.Key("delete"), "删除缓存…", gui.ButtonInline).Ghost().Disabled(busy || confirm != "").Clicked() {
								deleteVersion = r.version
							}
						})
					}
					if deleteVersion != "" {
						ui.Wrap(c, "删除 "+deleteVersion+" 的本地安装包？不会卸载应用。")
						if gui.Button(c.Key("keep-cache"), "保留缓存", gui.ButtonInline).Outline().Clicked() {
							deleteVersion = ""
						} else if gui.Button(c.Key("delete-cache"), "确认删除缓存", gui.ButtonInline).DestructiveOutline().Clicked() {
							r := nanaRelease{version: deleteVersion}
							deleteVersion = ""
							cache.start(inv.Invalidate, time.Minute, func(ctx context.Context) (string, error) { return nanaCacheAction(ctx, r, "删除缓存") })
						}
					}
					if cache.status == "已完成" {
						ui.Wrap(c, cache.value)
					} else if cache.status != "" {
						ui.Wrap(c, cache.status)
					}
				})
				managementSection(c, "官方稳定版", func() {
					ui.Wrap(c, "来源：M2Team/NanaZip · 最近 100 条发布中具有官方 SHA-256 的稳定包；安装前校验大小及摘要。")
					ui.Wrap(c, "缓存操作不改变安装状态。部署时优先复核缓存，无缓存则临时下载；卸载不会删除缓存。").Muted()
					switch {
					case releases.done != nil:
						ui.Wrap(c, "正在获取官方稳定版列表…").Muted()
					case releases.status != "" && releases.status != "已完成":
						ui.Wrap(c, releases.status)
						if gui.Button(c.Key("list"), "重新获取稳定版列表", gui.ButtonToolbar).Outline().Disabled(op.done != nil || confirm != "").Clicked() {
							page = 0
							releases.start(inv.Invalidate, time.Minute, nanaList)
						}
					}
					list := releases.value
					if transfer != nil {
						ui.Wrap(c, "正在下载缓存："+transferVersion)
						transfer.View(c)
						if gui.Button(c.Key("cancel-cache-download"), "取消下载缓存", gui.ButtonInline).Outline().Disabled(cache.cancel == nil).Clicked() {
							cache.cancel()
							cache.cancel = nil
						}
					}
					for i := page * 4; i < len(list) && i < page*4+4; i++ {
						r := list[i]
						order, _ := nanaVersion(current)
						label := "安装"
						switch {
						case current == r.version:
							label = "已安装"
						case current != "" && r.order < order:
							label = "降级至"
						case current != "":
							label = "升级至"
						}
						if gui.Button(c.Key("release-"+r.version), label+" "+r.version, gui.ButtonInline).Disabled(!ready || current == r.version).Clicked() {
							if order > r.order {
								pending = r
								confirm = "将 NanaZip 从 " + current + " 降级至 " + r.version + "？旧版本可能不兼容现有设置。"
							} else {
								start(r, false)
							}
						}
						ui.Row(c).Gap(8).Children(func() {
							for _, action := range []string{"下载缓存", "复核缓存"} {
								if gui.Button(c.Key(action+r.version), action, gui.ButtonInline).Ghost().Disabled(busy || local.done != nil || confirm != "").Clicked() {
									if action == "下载缓存" {
										progress := new(gui.DownloadProgress)
										progress.Report(0, r.size)
										transfer, transferVersion = progress, r.version
										cache.startWithResult(inv.Invalidate, 15*time.Minute, func(ctx context.Context) (string, error) {
											return nanaDownloadCache(ctx, r, func(n, total int64) {
												if progress.Report(n, total) {
													inv.Invalidate()
												}
											})
										})
									} else {
										cache.start(inv.Invalidate, 15*time.Minute, func(ctx context.Context) (string, error) { return nanaCacheAction(ctx, r, action) })
									}
								}
							}
						})
					}
					if len(list) > 4 {
						ui.Wrap(c, fmt.Sprintf("第 %d / %d 页", page+1, (len(list)+3)/4))
						ui.Row(c).Gap(8).Children(func() {
							if gui.Button(c.Key("prev"), "上一页", gui.ButtonInline).Ghost().Disabled(page == 0).Clicked() {
								page--
							}
							if gui.Button(c.Key("next"), "下一页", gui.ButtonInline).Ghost().Disabled((page+1)*4 >= len(list)).Clicked() {
								page++
							}
						})
					}
				})
			}
			if confirm != "" {
				managementSection(c, "请确认", func() {
					ui.Wrap(c, confirm)
					ui.Row(c).Gap(8).Children(func() {
						if gui.Button(c.Key("cancel"), "取消", gui.ButtonInline).Outline().Clicked() {
							confirm = ""
						}
						if gui.Button(c.Key("confirm"), "确认执行", gui.ButtonInline).Disabled(busy).Clicked() {
							start(pending, true)
						}
					})
				})
			}
			if op.status != "" {
				msg := op.status
				if op.done != nil {
					msg = "正在处理，请勿关闭归墟…"
				} else if msg == "已完成" {
					msg = op.value
				}
				ui.Wrap(c, msg)
			}
			if feedback != "" {
				ui.Wrap(c, feedback)
			}
		})
	}
}
