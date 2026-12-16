package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	vivagfx "github.com/vivaui/viva/gfx"
	vivaui "github.com/vivaui/viva/ui"

	machineinfo "guixu/internal/platform/windows/sysinfo"
	"guixu/internal/platform/windows/taskbartb"
	"guixu/internal/spec"
	gx "guixu/internal/ui"
)

// 任务栏透明页：内置 TaskbarTB 的启停 + 外观配置（方案 B 已接线）。
//
// 配置表单直接读写释放目录的 TaskbarTB.ini（口径见
// internal/platform/windows/taskbartb/config_windows.go）：未知键、注释、
// 软件内部键由平台层原样透传。页面摆全 21 个设置项（分段档位 / 滑条 /
// 底色 / 行为开关），实时生效：改动停手 600ms 自动校验并落盘，运行中
// 静默重启 TaskbarTB 生效。数值与档位文案都由平台层单点算好（判据②）。

// taskbarController 是页面对 TaskbarTB 生命周期与配置的口径：真实装配接
// taskbartb.Manager（真起真停、真读写 INI）；验收装配注入桩，保证测试零真实
// 副作用（绝不改机主任务栏、绝不碰真盘配置）。
type taskbarController interface {
	Status() taskbartb.Status
	Start() (taskbartb.Status, error)
	Stop() (taskbartb.Status, error)
	ReadConfig() (taskbartb.Config, error)
	WriteConfig(taskbartb.Config) error
	Restart() (taskbartb.Status, error)
}

func newTaskbarView(root string, inv *vivaapp.Invalidator) func(vivaui.C) {
	return taskbarView(taskbartb.New(root), inv)
}

// taskbarPlacementStartup 是 GUI 启动时的内置副本搬家接线（2026-12-16 裁定：
// 释放位从数据根 taskbartb\ 迁进落位树 versions\taskbartb\<版本>\）。
// 幂等：老位置不存在直接过去。结果只按封闭词表记行日志（红线：日志不写
// 路径与诊断原文），失败另打 stderr——专属页后续动作还会如实再报一次。
func taskbarPlacementStartup(root string) {
	mg, err := taskbartb.New(root).Migrate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "guixu: taskbartb 落位搬家未完成：", err)
		recordPlacementEvent(root, windowTaskbarMigrateFailed)
		return
	}
	if !mg.Empty() {
		recordPlacementEvent(root, windowTaskbarMigrated)
	}
}

func recordPlacementEvent(root string, event windowEvent) {
	logs, err := os.OpenRoot(filepath.Join(root, "logs"))
	if err != nil {
		return // 日志目录都开不出来，搬家结果不是能拦启动的事
	}
	defer logs.Close()
	_ = writeWindowEvent(logs, time.Now(), event)
}

func taskbarView(mgr taskbarController, inv *vivaapp.Invalidator) func(vivaui.C) {
	var current taskbartb.Status
	var probe ipJob[taskbartb.Status]   // 状态侦查（进页首查 + 手动刷新）
	var act ipJob[taskbartb.Status]     // 启动/停止/应用配置在途
	var last string                     // 上一次动作的如实结果文案
	var modes = taskbartb.ModeOptions() // 档位数值与文案由平台层给出
	var trayModes = taskbartb.TrayModeOptions()

	// 外观配置表单：draft 是屏面唯一形态，进页读盘一次；此后任何控件改动
	// 都写进 draft，停手 600ms 自动校验并落盘（运行中则静默重启生效）。
	var draft taskbartb.Config
	var probed bool
	var loadedOnce bool // 首帧读盘完成后表单常驻；之后的重读静默对齐，不清屏（机主反馈闪烁）
	var cfgErr string
	var cfgBad string    // 校验/应用失败的如实上屏
	var appliedAt string // 最近一次自动应用时刻
	var dirtySince time.Time
	// synced 是"盘上/上次成功写入"的基准形状。脏判定必须拿上一帧**帧末**
	// 的快照比——Switch 这类控件的点击在 view 跑之前就改了绑定值，帧首的
	// before 抓不到（机主实测"拨隐藏托盘再重启没生效"即此漏网）。
	var synced, lastDraft taskbartb.Config
	var writeSnap, flushSnap taskbartb.Config
	var wJob ipJob[error] // 自动写盘在途（只落 INI，不碰进程）
	var writeInFlight bool
	var pendingRestart bool // 已写盘但运行中的实例还没吃进新配置
	var aboutOpen bool
	var lastSeen time.Time
	var resetArmed time.Time // "恢复出厂"两步确认的第一击时刻 // 两次成帧间隔过大 = 离开过又回来，自动重探重读 // "关于"卡默认收起：排障时才看的信息不占日常视线
	var loadJob ipJob[taskbartb.Config]
	var opSl, maxOpSl, trayOpSl vivaui.SliderState
	// 底色走原生色板：机主只挑颜色，十六进制由色板反推，不许手输。
	var colorPk, trayPk vivaui.ColorPickerState
	var colorVal, trayVal vivagfx.Color
	syncSliders := func() {
		opSl.Value = float32(draft.Opacity)
		maxOpSl.Value = float32(draft.MaximizedOpacity)
		trayOpSl.Value = float32(draft.TrayOpacity)
	}
	syncColors := func() {
		colorVal = taskbarHexToColor(draft.Color)
		trayVal = taskbarHexToColor(draft.TrayColor)
	}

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
		if now := time.Now(); !lastSeen.IsZero() && now.Sub(lastSeen) >= 1500*time.Millisecond {
			// 切走又切回：屏上不许挂着旧快照逼机主手点刷新——状态重探；
			// 配置只在没有未落盘草稿时重读（有草稿等它自动应用，别吞改动）。
			refresh()
			if draft == synced {
				cfgErr = ""
				startLoad() // 没有未落盘草稿才重读；表单常驻不清屏
			}
		}
		lastSeen = time.Now()
		probe.poll()
		wasBusy := act.done != nil
		act.poll()
		lWasBusy := loadJob.done != nil
		loadJob.poll()
		wWasBusy := wJob.done != nil
		wJob.poll()
		if probe.status == "" {
			refresh() // 进页即探一次，状态彽标不空挂
		}
		if probe.status == "已完成" {
			current = probe.value
			probed = true
		}
		if loadJob.done == nil && loadJob.status == "" {
			startLoad() // 进页只起一次；失败由卡片里的重试钮再拉
		}
		if lWasBusy && loadJob.done == nil {
			if loadJob.status == "已完成" {
				cfgErr = ""
				// 首帧无条件铺底；之后的重读只在"屏上没有未落盘改动"时静默
				// 对齐盘上真值，机主手上有草稿绝不被回灌覆盖。
				if !loadedOnce || draft == synced {
					draft = loadJob.value
					synced, lastDraft = draft, draft
					syncSliders()
					syncColors()
				}
				loadedOnce = true
			} else if !loadedOnce {
				cfgErr = loadJob.status
			}
		}
		if wasBusy && act.done == nil {
			// 动作落定：成功用平台的如实 Note，失败把错误与逐实例结果都摆出来。
			if act.status == "已完成" {
				last = act.value.Note
				current = act.value    // 过渡显示：这是平台动作当场实测的返回值。
				pendingRestart = false // 启动/停止/重启都把"待重启"翻篇
				synced = flushSnap     // 动作里冲过盘的草稿按写出去的对齐基准
			} else {
				last = act.status
				if act.value.Note != "" {
					last += " · " + act.value.Note
				}
			}
			// 成败都立刻重探，且旧侦查（在途或已完成）一律作废：屏上状态以
			// 动作后的新实测为准，不等旧结果回来把状态覆盖回去、逼人手点刷新。
			refresh()
		}
		writeInFlight = wJob.done != nil
		if wWasBusy && wJob.done == nil {
			if wJob.status == "已完成" {
				// 落盘成功：基准对齐写出去的那份；运行中的实例还没吃进
				// 新配置，挂出重启按钮；未运行就一句话说明白。
				synced = writeSnap
				pendingRestart = current.Running
			} else {
				cfgBad = "写盘失败：" + wJob.status
				synced = draft // 停止重试风暴；机主再动一下才会再发
			}
		}
		working := act.done != nil

		// 自动写盘泵：停手 600ms 且没有动作在途就校验并落 INI。
		// 只写文件、绝不碰进程——任务栏闪不闪由机主点「重启生效」决定。
		if !dirtySince.IsZero() && draft != synced && !working && !writeInFlight && time.Since(dirtySince) >= 600*time.Millisecond {
			if err := taskbartb.Validate(draft); err != nil {
				cfgBad = err.Error()
				dirtySince = time.Time{}
			} else {
				cfgBad = ""
				draft = taskbartb.Normalize(draft)
				syncSliders()
				syncColors()
				snapshot := draft
				writeSnap = snapshot
				writeInFlight = true
				appliedAt = time.Now().Format("15:04:05")
				wJob.start(inv.Invalidate, 10*time.Second, func(context.Context) (error, error) {
					return nil, mgr.WriteConfig(snapshot)
				})
				dirtySince = time.Time{}
			}
		}
		shell := gx.PageShell{
			ID:      spec.FeatureTaskbarTB,
			Kind:    "桌面工具",
			Title:   "任务栏透明（TaskbarTB）",
			Summary: "启停内置的 TaskbarTB 任务栏透明工具；全部设置停手半秒自动写入 TaskbarTB.ini，运行中点「重启生效」刷新任务栏。",
		}
		shell.View(c, func(string) {
			gx.SectionCardInline(c, "运行状态", func() {
				// 整卡一行：标题、徽标、启停重、上次操作同排，不换行（机主要求）。
				switch {
				case working:
					gx.Badge(c, "执行中…", gx.BadgeNeutral)
				case current.Running:
					label := fmt.Sprintf("运行中 · PID %d", current.PID)
					if current.Instances > 1 {
						label = fmt.Sprintf("运行中 · %d 个实例", current.Instances)
					}
					gx.Badge(c, label, gx.BadgeAccent)
				case probe.status != "" && probe.status != "已完成" && !probed:
					gx.Badge(c, probe.status, gx.BadgeNeutral)
				default:
					gx.Badge(c, "未运行", gx.BadgeNeutral)
				}
				if !current.Running && !working {
					if vivaui.Button(c.Key("taskbar-start"), "启动").Clicked() {
						last = ""
						flushed := draft
						flushSnap = flushed
						hadDirty := draft != synced
						act.start(inv.Invalidate, 30*time.Second, func(context.Context) (taskbartb.Status, error) {
							if err := flushDraft(mgr, flushed, hadDirty); err != nil {
								return taskbartb.Status{}, err
							}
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
					rb := vivaui.Button(c.Key("taskbar-restart"), "重启生效").Outline()
					if writeInFlight {
						rb.Disabled(true) // 别跟自动写盘抢同一份 INI
					}
					if rb.Clicked() {
						last = ""
						flushed := draft
						flushSnap = flushed
						hadDirty := draft != synced
						act.start(inv.Invalidate, 30*time.Second, func(context.Context) (taskbartb.Status, error) {
							if err := flushDraft(mgr, flushed, hadDirty); err != nil {
								return taskbartb.Status{}, err
							}
							return mgr.Restart()
						})
					}
				}
				if last != "" {
					vivaui.Wrap(c, "上次操作："+last).Grow(1)
				}
			})
			gx.SectionCard(c, "外观配置", func() {
				ready := loadedOnce
				switch {
				case cfgBad != "":
					vivaui.Wrap(c, cfgBad).FillWidth().Color(c.Theme().Danger)
				case writeInFlight:
					vivaui.Wrap(c, "正在写入配置…").FillWidth().Muted()
				case pendingRestart:
					vivaui.Wrap(c, fmt.Sprintf("已写入 · %s · 任务栏外观还吃着旧配置，点上方「重启生效」刷新", appliedAt)).FillWidth().Color(c.Theme().WarningColor())
				case appliedAt != "":
					vivaui.Wrap(c, fmt.Sprintf("已写入 · %s · %s", appliedAt, cond(current.Running, "与运行实例一致", "下次启动生效"))).FillWidth().Color(c.Theme().Success)
				case dirtySince.IsZero() && ready:
					vivaui.Wrap(c, "改动停手约半秒自动写入 TaskbarTB.ini；运行实例不会自己重启，点「重启生效」才刷新任务栏").FillWidth().Muted()
				}
				sub := func(t string) {
					vivaui.Text(c, t).Bold()
				}
				segRow := func(key, label, hint string, val *int, opts []taskbartb.ModeOption, disabled bool) {
					vivaui.Column(c).Gap(4).FillWidth().Children(func() {
						vivaui.Row(c).Gap(6).Items(vivaui.Center).Children(func() {
							vivaui.Text(c, label)
							if hint != "" {
								vivaui.Text(c, hint).Muted()
							}
						})
						vivaui.Row(c.Key(key)).Gap(4).Pad(4).Radius(8).Background(c.Theme().Muted).Items(vivaui.Center).Children(func() {
							for _, o := range opts {
								tab := vivaui.TabBase(c.Key(key+"-"+strconv.Itoa(o.Value)), val, o.Value, o.Label).
									Height(28).PadX(8).Radius(6).Items(vivaui.Center)
								if disabled {
									tab.Disabled(true)
								}
								if *val == o.Value {
									tab.Background(c.Theme().Primary).Transition().Children(func() {
										vivaui.Text(c, o.Label).Color(c.Theme().PrimaryForeground)
									})
								} else {
									tab.Transition().Children(func() { vivaui.Text(c, o.Label) })
								}
							}
						})
					})
				}
				opacity := func(key, label string, sl *vivaui.SliderState, target *int, disabled bool) {
					vivaui.Row(c).Gap(8).Items(vivaui.Center).FillWidth().Children(func() {
						vivaui.Text(c, label).Bold()
						sb := vivaui.Slider(c.Key(key), sl).Range(0, 100).Step(1).Grow(1)
						if disabled {
							sb.Disabled(true)
						}
						vivaui.Text(c, fmt.Sprintf("%3d%%", int(sl.Value+.5))).Muted()
						if v := int(sl.Value + .5); v != *target {
							*target = v
						}
					})
				}
				colorField := func(key, label string, target *string, pk *vivaui.ColorPickerState, cv *vivagfx.Color, disabled bool) {
					vivaui.Row(c).Gap(8).Items(vivaui.Center).FillWidth().Children(func() {
						vivaui.Text(c, label).Bold()
						cp := vivaui.ColorPicker(c.Key(key+"-pick"), pk, cv, label).Live(true)
						if disabled {
							cp.Disabled(true)
						}
						if pk.Applied() {
							*target = taskbarColorToHex(*cv)
						}
					})
				}
				if !loadedOnce {
					if loadJob.done != nil {
						vivaui.Wrap(c, "正在读取盘上配置…").FillWidth().Muted()
					} else {
						vivaui.Wrap(c, cond(cfgErr != "", cfgErr, "配置未载入。")).FillWidth().Color(c.Theme().WarningColor())
						if vivaui.Button(c.Key("taskbar-cfg-retry"), "重新读取").Outline().Disabled(working).Clicked() {
							cfgErr = ""
							startLoad()
						}
					}
				}
				win11 := machineinfo.BuildNumber() >= 22000
				if ready {
					vivaui.Row(c.Key("taskbar-groups")).FillWidth().Gap(14).Items(vivaui.Start).Children(func() {
						vivaui.Column(c).Grow(1).Gap(8).Children(func() {
							sub("任务栏本体")
							segRow("taskbar-mode", "模式", "", &draft.Mode, modes, working)
							opacity("taskbar-opacity", "不透明度", &opSl, &draft.Opacity, working || draft.Mode == 4)
							colorField("taskbar-color", "底色", &draft.Color, &colorPk, &colorVal, working)
						})
						vivaui.Column(c).Grow(1).Gap(8).Children(func() {
							sub("窗口最大化时")
							segRow("taskbar-maxmode", "外观", "", &draft.MaximizedMode, taskbartb.MaximizedModeOptions(), working)
							opacity("taskbar-maxopacity", "最大化不透明度", &maxOpSl, &draft.MaximizedOpacity, working || draft.MaximizedMode == -1 || draft.MaximizedMode == 4)
							vivaui.Switch(c.Key("taskbar-maxoverlap"), &draft.MaximizedOverlap, "窗口挡住任务栏时也生效").Disabled(working)
						})
						vivaui.Column(c).Grow(1).Gap(8).Children(func() {
							sub("托盘与面板")
							if !win11 {
								vivaui.Wrap(c, "本机是 Windows 10：托盘面板与快速设置一档由软件忽略，页面照实禁用。").FillWidth().Muted()
							}
							segRow("taskbar-traymode", "外观", "", &draft.TrayMode, trayModes, working || !win11)
							opacity("taskbar-trayopacity", "托盘不透明度", &trayOpSl, &draft.TrayOpacity, working || !win11 || draft.TrayMode == -1 || draft.TrayMode == 4)
							colorField("taskbar-traycolor", "托盘底色", &draft.TrayColor, &trayPk, &trayVal, working || !win11 || draft.TrayMode == -1)
							segRow("taskbar-panel", "面板后有窗口时", "仅 Win11", &draft.PanelOverWindow, taskbartb.PanelOverWindowOptions(), working)
						})
					})
					vivaui.Divider(c)
					sub("行为开关")
					vivaui.Grid(c.Key("taskbar-switches"), 268).FillWidth().Gap(14).Children(func() {
						vivaui.Switch(c.Key("taskbar-auto-reapply"), &draft.AutoReapply, "管理器重启后自动重新应用").Disabled(working)
						vivaui.Switch(c.Key("taskbar-pause-full"), &draft.PauseOnFullscreen, "全屏程序前台时暂停").Disabled(working)
						vivaui.Switch(c.Key("taskbar-restore-exit"), &draft.RestoreOnExit, "退出时恢复系统默认外观").Disabled(working)
						vivaui.Switch(c.Key("taskbar-win11-module"), &draft.Win11ModuleDisabled, "禁用 Win11 模块").Disabled(working || !win11)
						vivaui.Switch(c.Key("taskbar-white-text"), &draft.AutoWhiteText, "自动把任务栏文字设为白色").Disabled(working)
						vivaui.Switch(c.Key("taskbar-hide-tray"), &draft.HideTrayIcon, "隐藏 TaskbarTB 自身托盘图标").Disabled(working)
						vivaui.Switch(c.Key("taskbar-startmenu"), &draft.StartMenuNormal, "开始菜单时暂复外观（仅 Win10）").Disabled(working || win11)
						vivaui.Switch(c.Key("taskbar-log"), &draft.Log, "写运行日志（排障用）").Disabled(working)
						vivaui.Switch(c.Key("taskbar-overflow-follow"), &draft.TaskbarOverflowFollow, "溢出面板跟随任务栏外观").Disabled(working || !win11)
						vivaui.Switch(c.Key("taskbar-quick-follow"), &draft.QuickSettingsFollow, "快速设置面板跟随托盘面板").Disabled(working || !win11)
						vivaui.Switch(c.Key("taskbar-quick-white"), &draft.QuickSettingsWhiteText, "快速设置面板用白色文字").Disabled(working || !win11)
					})
				}
				// 帧末脏判定：以"盘上基准"论有无欠账——与基准一致就撤表；
				// 有欠账且这一帧真动了，才刷新去抖钟（动作里已冲刷的草稿
				// 也在这里归零，防泵再补一班冗余写盘把「待重启」翻回真）。
				if draft == synced {
					dirtySince = time.Time{}
				} else if draft != lastDraft {
					dirtySince = time.Now()
				}
				lastDraft = draft
				vivaui.Row(c).Gap(8).Items(vivaui.Center).FillWidth().Children(func() {
					if vivaui.Button(c.Key("taskbar-cfg-reload"), "从盘上重新读取").Outline().Disabled(working || loadJob.done != nil).Clicked() {
						cfgErr = ""
						startLoad()
					}
					armed := ready && !resetArmed.IsZero() && time.Since(resetArmed) < 5*time.Second
					rb := vivaui.Button(c.Key("taskbar-cfg-reset"), cond(armed, "确认恢复出厂默认（再点一次）", "恢复出厂默认"))
					if armed {
						rb.DestructiveOutline()
					} else {
						rb.Outline()
					}
					if rb.Disabled(working || !ready).Clicked() {
						if armed {
							draft = taskbartb.DefaultConfig()
							syncSliders()
							syncColors()
							resetArmed = time.Time{}
						} else {
							resetArmed = time.Now()
							inv.Invalidate()
						}
					}
					if !armed {
						vivaui.Wrap(c, "手动改过 INI 后点左边对齐；恢复出厂会走同一班自动写盘。").Muted()
					}
				})
			})
			gx.SectionCard(c, "关于这份 TaskbarTB", func() {
				if vivaui.Button(c.Key("taskbar-about-toggle"),
					map[bool]string{true: "▾ 收起", false: "▸ 展开"}[aboutOpen]).Outline().Clicked() {
					aboutOpen = !aboutOpen
				}
				if aboutOpen {
					vivaui.Wrap(c, "内置副本由机主提供（文件版本 1.52.0.0，字节原样嵌入），释放到数据根 "+taskbartb.RelDir()+"\\TaskbarTB.exe，与托管软件同一棵落位树、同一本账；归墟按这条路径认进程、做启停。").FillWidth().Muted()
					vivaui.Wrap(c, "本页摆全 21 个设置项，改动停手约半秒自动改写释放目录的 TaskbarTB.ini（软件自产的未知键与注释原样保留）；正在运行时静默重启生效，未在运行则下次启动生效。它托盘菜单里的开关（如开机自启）仍归它自己管。").FillWidth().Muted()
					vivaui.Wrap(c, fmt.Sprintf("随附字节 %d KiB（SHA-256 前 8 位 %s），由内置功能页体积闸兜底。",
						taskbartb.EmbeddedBytes()/1024, taskbartb.EmbeddedSHA256()[:8])).FillWidth().Muted()
				}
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

// flushDraft 是启动/重启前的强制落盘：去抖窗口（600ms）里机主点了动作，
// 草稿还没走自动泵——不先冲干净，动作吃的就是旧 INI（机主实测的
// "拨了隐藏托盘再重启没生效" 即此坑）。校验不过就拦下整个动作。
func flushDraft(mgr taskbarController, c taskbartb.Config, hadDirty bool) error {
	if !hadDirty {
		return nil
	}
	if err := taskbartb.Validate(c); err != nil {
		return err
	}
	return mgr.WriteConfig(taskbartb.Normalize(c))
}

func cond(ok bool, a, b string) string {
	if ok {
		return a
	}
	return b
}

// taskbarHexToColor 把 #RGB / #RRGGBB / #RRGGBBAA 读成色板色（AA 忽略——
// TaskbarTB 的不透明度是独立键，色板只管 RGB）。读不动就退到纯黑。
func taskbarHexToColor(s string) vivagfx.Color {
	b := strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(b) == 3 {
		b = string([]byte{b[0], b[0], b[1], b[1], b[2], b[2]})
	}
	if len(b) < 6 {
		return vivagfx.Color{}
	}
	v := func(i int) float32 {
		n, err := strconv.ParseUint(b[i:i+2], 16, 8)
		if err != nil {
			return 0
		}
		return float32(n) / 255
	}
	return vivagfx.Color{Red: v(0), Green: v(2), Blue: v(4), Alpha: 1}
}

// taskbarColorToHex 是反方向：色板色 → 落盘口径的大写 #RRGGBB。
func taskbarColorToHex(col vivagfx.Color) string {
	ch := func(x float32) uint8 {
		if x < 0 {
			x = 0
		}
		if x > 1 {
			x = 1
		}
		return uint8(x*255 + .5)
	}
	return fmt.Sprintf("#%02X%02X%02X", ch(col.Red), ch(col.Green), ch(col.Blue))
}
