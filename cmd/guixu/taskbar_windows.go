package main

import (
	"context"
	"fmt"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	vivaui "github.com/vivaui/viva/ui"

	"guixu/internal/platform/windows/taskbartb"
	"guixu/internal/spec"
	gx "guixu/internal/ui"
)

// 任务栏透明页（方案 C）：只管内置 TaskbarTB 的启停与状态。
//
// 详细配置（模式/颜色/透明度）留在 TaskbarTB 自己的托盘里 —— 页面不复制
// 一套配置界面，也不去写它的 INI；平台层的预留扩展点见
// internal/platform/windows/taskbartb/config_windows.go（Config / BuildINI，
// 方案 B 升级时在此页「启停」卡片旁加表单卡片即可）。

// taskbarController 是页面对 TaskbarTB 生命周期的口径：真实装配接
// taskbartb.Manager（真起真停）；验收装配注入桩，保证测试零真实副作用
// （绝不改机主任务栏）。
type taskbarController interface {
	Status() taskbartb.Status
	Start() (taskbartb.Status, error)
	Stop() (taskbartb.Status, error)
}

func newTaskbarView(root string, inv *vivaapp.Invalidator) func(vivaui.C) {
	return taskbarView(taskbartb.New(root), inv)
}

func taskbarView(mgr taskbarController, inv *vivaapp.Invalidator) func(vivaui.C) {
	var current taskbartb.Status
	var probe ipJob[taskbartb.Status] // 状态侦查（进页首查 + 手动刷新）
	var act ipJob[taskbartb.Status]   // 启动/停止在途
	var last string                   // 上一次动作的如实结果文案
	refresh := func() {
		probe.restart(inv.Invalidate, 10*time.Second, func(context.Context) (taskbartb.Status, error) {
			return mgr.Status(), nil
		})
	}
	return func(c vivaui.C) {
		probe.poll()
		wasBusy := act.done != nil
		act.poll()
		if probe.status == "" {
			refresh() // 进页即探一次，状态彽标不空挂
		}
		if probe.status == "已完成" {
			current = probe.value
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
		}
		working := act.done != nil
		shell := gx.PageShell{
			ID:      spec.FeatureTaskbarTB,
			Kind:    "桌面工具",
			Title:   "任务栏透明（TaskbarTB）",
			Summary: "启停内置的 TaskbarTB 任务栏透明工具；详细透明度、颜色在它自己的托盘里调。",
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
			gx.SectionCard(c, "关于这份 TaskbarTB", func() {
				vivaui.Wrap(c, "内置副本由机主提供（版本 1.0.0.0，字节原样嵌入），首次启动时释放到数据根 taskbartb\\TaskbarTB.exe，此后归墟按这条路径认进程、做启停。").FillWidth().Muted()
				vivaui.Wrap(c, "透明度、颜色、任务栏模式等详细配置在 TaskbarTB 自己的托盘图标里调；本页不代管这些设置。").FillWidth().Muted()
				vivaui.Wrap(c, fmt.Sprintf("随附字节 %d KiB（SHA-256 前 8 位 %s），由内置功能页体积闸兜底。",
					taskbartb.EmbeddedBytes()/1024, taskbartb.EmbeddedSHA256()[:8])).FillWidth().Muted()
				// 预留扩展点（方案 C → B）：这里将来加一张「透明度配置」卡片，
				// 调 taskbartb.BuildINI 生成 INI、在 Start 前写入释放目录。
				// 本期 BuildINI 一律报 ErrConfigNotWired，页面也就绝不画半成品表单。
			})
		})
	}
}
