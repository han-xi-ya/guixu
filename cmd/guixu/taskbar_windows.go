package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	vivaui "github.com/vivaui/viva/ui"

	"guixu/internal/platform/windows/taskbartb"
	"guixu/internal/spec"
	gx "guixu/internal/ui"
)

// 任务栏透明页：内置 TaskbarTB 的启停 + 外观配置（方案 B 已接线）。
//
// 配置表单直接读写释放目录的 TaskbarTB.ini（口径见
// internal/platform/windows/taskbartb/config_windows.go）：未知键、注释、
// 软件内部键由平台层原样透传，页面只摆机主真正会调的三项——
// 模式 / 不透明度 / 底色。数值与状态文案都由平台层单点算好（判据②）。

// taskbarController 是页面对 TaskbarTB 生命周期与配置的口径：真实装配接
// taskbartb.Manager（真起真停、真读写 INI）；验收装配注入桩，保证测试零真实
// 副作用（绝不改机主任务栏、绝不碰真盘配置）。
type taskbarController interface {
	Status() taskbartb.Status
	Start() (taskbartb.Status, error)
	Stop() (taskbartb.Status, error)
	ReadConfig() (taskbartb.Config, error)
	ApplyConfig(taskbartb.Config) (taskbartb.Status, error)
}

func newTaskbarView(root string, inv *vivaapp.Invalidator) func(vivaui.C) {
	return taskbarView(taskbartb.New(root), inv)
}

func taskbarView(mgr taskbarController, inv *vivaapp.Invalidator) func(vivaui.C) {
	var current taskbartb.Status
	var probe ipJob[taskbartb.Status]   // 状态侦查（进页首查 + 手动刷新）
	var act ipJob[taskbartb.Status]     // 启动/停止/应用配置在途
	var last string                     // 上一次动作的如实结果文案
	var modes = taskbartb.ModeOptions() // 档位数值与文案由平台层给出
	var trayModes = taskbartb.TrayModeOptions()

	// 外观配置表单：进页读一次盘上生效值，应用后重读对齐落盘形状。
	var cfgDisk taskbartb.Config
	var cfgLoaded bool
	var cfgErr string
	var cfgBad string // 表单校验错（未提交）
	var loadJob ipJob[taskbartb.Config]
	var modeSel = modes[0]
	var opacityText, colorText string
	var traySel = trayModes[0]
	var trayOpacityText, trayColorText string
	var quickFollow bool

	refresh := func() {
		probe.restart(inv.Invalidate, 10*time.Second, func(context.Context) (taskbartb.Status, error) {
			return mgr.Status(), nil
		})
	}
	startLoad := func() {
		loadJob.restart(inv.Invalidate, 10*time.Second, func(context.Context) (taskbartb.Config, error) {
			return mgr.ReadConfig()
		})
	}
	return func(c vivaui.C) {
		probe.poll()
		wasBusy := act.done != nil
		act.poll()
		loadJob.poll()
		if probe.status == "" {
			refresh() // 进页即探一次，状态彽标不空挂
		}
		if probe.status == "已完成" {
			current = probe.value
		}
		if loadJob.done == nil && loadJob.status == "" {
			startLoad() // 进页只起一次；失败由卡片里的重试钮再拉
		}
		if loadJob.status == "已完成" && !cfgLoaded {
			cfgDisk = loadJob.value
			cfgLoaded = true
			cfgErr = ""
			opacityText = strconv.Itoa(cfgDisk.Opacity)
			colorText = cfgDisk.Color
			trayOpacityText = strconv.Itoa(cfgDisk.TrayOpacity)
			trayColorText = cfgDisk.TrayColor
			quickFollow = cfgDisk.QuickSettingsFollow
			for _, o := range modes {
				if o.Value == cfgDisk.Mode {
					modeSel = o
				}
			}
			for _, o := range trayModes {
				if o.Value == cfgDisk.TrayMode {
					traySel = o
				}
			}
		}
		if loadJob.status != "" && loadJob.status != "已完成" && !cfgLoaded {
			cfgErr = loadJob.status
		}
		if wasBusy && act.done == nil {
			// 动作落定：成功用平台的如实 Note，失败把错误与逐实例结果都摆出来。
			if act.status == "已完成" {
				last = act.value.Note
				current = act.value // 过渡显示：这是平台动作当场实测的返回值。
			} else {
				last = act.status
				if act.value.Note != "" {
					last += " · " + act.value.Note
				}
			}
			// 成败都立刻重探，且旧侦查（在途或已完成）一律作废：屏上状态以
			// 动作后的新实测为准，不等旧结果回来把状态覆盖回去、逼人手点刷新。
			refresh()
			if cfgLoaded || cfgErr != "" {
				cfgLoaded, cfgErr = false, ""
				startLoad() // 应用/重启后表单跟盘上真值对齐（含规整后的大写底色）
			}
		}
		working := act.done != nil
		shell := gx.PageShell{
			ID:      spec.FeatureTaskbarTB,
			Kind:    "桌面工具",
			Title:   "任务栏透明（TaskbarTB）",
			Summary: "启停内置的 TaskbarTB 任务栏透明工具；模式、不透明度、底色由本页直接写它的 TaskbarTB.ini。",
		}
		shell.View(c, func(string) {
			gx.SectionCard(c, "运行状态", func() {
				vivaui.Row(c.Key("taskbar-state")).FillWidth().Items(vivaui.Center).Gap(8).Children(func() {
					switch {
					case working:
						gx.Badge(c, "执行中…", gx.BadgeNeutral)
					case current.Running:
						label := fmt.Sprintf("运行中 · PID %d", current.PID)
						if current.Instances > 1 {
							label = fmt.Sprintf("运行中 · %d 个实例", current.Instances)
						}
						gx.Badge(c, label, gx.BadgeAccent)
					case probe.status != "" && probe.status != "已完成":
						gx.Badge(c, probe.status, gx.BadgeNeutral)
					default:
						gx.Badge(c, "未运行", gx.BadgeNeutral)
					}
					if !current.Running && !working {
						if vivaui.Button(c.Key("taskbar-start"), "启动").Clicked() {
							last = ""
							act.start(inv.Invalidate, 30*time.Second, func(context.Context) (taskbartb.Status, error) {
								return mgr.Start()
							})
						}
					}
					if current.Running && !working {
						if vivaui.Button(c.Key("taskbar-stop"), "停止").DestructiveOutline().Clicked() {
							last = ""
							act.start(inv.Invalidate, 30*time.Second, func(context.Context) (taskbartb.Status, error) {
								return mgr.Stop()
							})
						}
					}
					if vivaui.Button(c.Key("taskbar-refresh"), "刷新状态").Outline().Disabled(working).Clicked() {
						refresh()
					}
				})
				if current.Note != "" && !working {
					vivaui.Wrap(c, current.Note).FillWidth().Muted()
				}
				if last != "" {
					vivaui.Wrap(c, "上次操作："+last).FillWidth()
				}
			})
			gx.SectionCard(c, "外观配置", func() {
				switch {
				case loadJob.done != nil:
					vivaui.Wrap(c, "正在读取盘上配置…").FillWidth().Muted()
				case !cfgLoaded:
					vivaui.Wrap(c, cond(cfgErr != "", cfgErr, "配置未载入。")).FillWidth().Color(c.Theme().WarningColor())
					if vivaui.Button(c.Key("taskbar-cfg-retry"), "重新读取").Outline().Disabled(working).Clicked() {
						cfgErr = ""
						startLoad()
					}
				default:
					vivaui.Flow(c).FillWidth().Gap(10).Items(vivaui.Center).Children(func() {
						vivaui.Column(c).Gap(4).Children(func() {
							vivaui.Text(c, "外观模式").Bold()
							vivaui.Select(c.Key("taskbar-mode"), &modeSel, modes, func(v taskbartb.ModeOption) string { return v.Label }).Width(120).Disabled(working)
						})
						vivaui.Column(c).Gap(4).Children(func() {
							vivaui.Text(c, "不透明度 · 0 到 100（0 = 完全透明）").Bold()
							vivaui.TextField(c.Key("taskbar-opacity"), &opacityText, "不透明度", "0–100").Width(120).Disabled(working)
						})
						vivaui.Column(c).Gap(4).Children(func() {
							vivaui.Text(c, "底色 · #RRGGBB（亚克力与纯色模式使用）").Bold()
							vivaui.TextField(c.Key("taskbar-color"), &colorText, "底色", "#RRGGBB").Width(140).Disabled(working)
						})
					})
					vivaui.Flow(c).FillWidth().Gap(10).Items(vivaui.Center).Children(func() {
						vivaui.Column(c).Gap(4).Children(func() {
							vivaui.Text(c, "托盘面板外观 · 仅 Win11").Bold()
							vivaui.Select(c.Key("taskbar-tray-mode"), &traySel, trayModes, func(v taskbartb.ModeOption) string { return v.Label }).Width(130).Disabled(working)
						})
						vivaui.Column(c).Gap(4).Children(func() {
							vivaui.Text(c, "托盘不透明度 · 0 到 100").Bold()
							vivaui.TextField(c.Key("taskbar-tray-opacity"), &trayOpacityText, "托盘不透明度", "0–100").Width(120).Disabled(working)
						})
						vivaui.Column(c).Gap(4).Children(func() {
							vivaui.Text(c, "托盘底色 · #RRGGBB").Bold()
							vivaui.TextField(c.Key("taskbar-tray-color"), &trayColorText, "托盘底色", "#RRGGBB").Width(140).Disabled(working)
						})
						vivaui.Checkbox(c.Key("taskbar-quick-follow"), &quickFollow, "快速设置面板跟随托盘")
					})
					vivaui.Wrap(c, fmt.Sprintf("盘上生效值：任务栏 %s · 不透明度 %s · 底色 %s；托盘 %s · 不透明度 %s · 底色 %s · 快速设置%s。全透明和模糊不使用底色；托盘选「跟随任务栏」时不使用托盘的不透明度与底色。",
						modeText(modes, cfgDisk.Mode), taskbartb.OpacityText(cfgDisk.Opacity), cfgDisk.Color,
						modeText(trayModes, cfgDisk.TrayMode), taskbartb.OpacityText(cfgDisk.TrayOpacity), cfgDisk.TrayColor,
						map[bool]string{true: "跟随", false: "不跟随"}[cfgDisk.QuickSettingsFollow])).FillWidth().Muted()
					vivaui.Flow(c).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
						if vivaui.Button(c.Key("taskbar-apply"), "应用并重启生效").Disabled(working).Clicked() {
							draft := cfgDisk
							draft.Mode = modeSel.Value
							draft.Color = colorText
							draft.TrayMode = traySel.Value
							draft.TrayColor = trayColorText
							draft.QuickSettingsFollow = quickFollow
							op, err := strconv.Atoi(strings.TrimSpace(opacityText))
							if err != nil {
								cfgBad = "不透明度要填 0 到 100 的整数"
							} else {
								draft.Opacity = op
								top, terr := strconv.Atoi(strings.TrimSpace(trayOpacityText))
								if terr != nil {
									cfgBad = "托盘不透明度要填 0 到 100 的整数"
								} else {
									draft.TrayOpacity = top
									if verr := taskbartb.Validate(draft); verr != nil {
										cfgBad = verr.Error()
									} else {
										cfgBad = ""
										last = ""
										act.start(inv.Invalidate, 30*time.Second, func(context.Context) (taskbartb.Status, error) {
											return mgr.ApplyConfig(draft)
										})
									}
								}
							}
						}
						if cfgBad != "" {
							vivaui.Text(c, cfgBad).Color(c.Theme().WarningColor())
						}
					})
				}
			})
			gx.SectionCard(c, "关于这份 TaskbarTB", func() {
				vivaui.Wrap(c, "内置副本由机主提供（文件版本 1.52.0.0，字节原样嵌入），首次启动时释放到数据根 taskbartb\\TaskbarTB.exe，此后归墟按这条路径认进程、做启停。").FillWidth().Muted()
				vivaui.Wrap(c, "「应用并重启生效」直接改写释放目录的 TaskbarTB.ini（软件自产的未知键与注释原样保留）；正在运行时先停再起，未在运行则下次启动生效。它托盘菜单里的开关（如开机自启）仍归它自己管。").FillWidth().Muted()
				vivaui.Wrap(c, fmt.Sprintf("随附字节 %d KiB（SHA-256 前 8 位 %s），由内置功能页体积闸兜底。",
					taskbartb.EmbeddedBytes()/1024, taskbartb.EmbeddedSHA256()[:8])).FillWidth().Muted()
			})
		})
	}
}

// modeText 把盘上的模式数值换成人话档位名；档位表外（手改坏值）如实带出原值。
func modeText(modes []taskbartb.ModeOption, v int) string {
	for _, o := range modes {
		if o.Value == v {
			return o.Label
		}
	}
	return "非法档 " + strconv.Itoa(v)
}

func cond(ok bool, a, b string) string {
	if ok {
		return a
	}
	return b
}
