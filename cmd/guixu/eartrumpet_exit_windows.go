package main

import (
	"context"
	"fmt"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"guixu/internal/platform/windows/procexec"
	"guixu/internal/platform/windows/procinfo"
	gxui "guixu/internal/ui"
	"time"
)

func earExitPanel(inv *app.Invalidator, p windowsPackage) func(ui.C, bool) {
	var scan ipJob[[]procinfo.Process]
	var stop ipJob[string]
	var target *procinfo.Process
	refresh := func() {
		target = nil
		scan.start(inv.Invalidate, 10*time.Second, func(context.Context) ([]procinfo.Process, error) {
			return procexec.PackageInstances("EarTrumpet.exe", p.family)
		})
	}
	return func(c ui.C, blocked bool) {
		scan.poll()
		working := stop.done != nil
		stop.poll()
		if working && stop.done == nil || scan.status == "" {
			refresh()
		}
		ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, "直装版运行状态").Bold()
			switch {
			case scan.status == "":
			case scan.status != "已完成":
				gxui.Badge(c, scan.status, gxui.BadgeNeutral)
			case len(scan.value) == 0:
				gxui.Badge(c, "未运行", gxui.BadgeNeutral)
			default:
				gxui.Badge(c, "运行中", gxui.BadgeAccent)
			}
		})
		if scan.status == "已完成" && len(scan.value) == 0 {
			ui.Wrap(c, "未发现当前用户、当前会话的直装版实例。")
		}
		if stop.status != "" {
			ui.Wrap(c, stop.status+" "+stop.value)
		}
		if target != nil {
			ui.Wrap(c, fmt.Sprintf("确认结束直装版 PID %d？这会强制退出该进程，不卸载软件、不关闭登录自启。", target.PID))
			if gxui.Button(c.Key("cancel-exit"), "取消退出", gxui.ButtonInline).Outline().Clicked() {
				target = nil
				return
			}
			if gxui.Button(c.Key("confirm-exit"), "确认结束此进程", gxui.ButtonInline).DestructiveOutline().Disabled(blocked).Clicked() {
				proc := *target
				target = nil
				stop.start(inv.Invalidate, 10*time.Second, func(context.Context) (string, error) {
					if err := procexec.EndPackageInstance(proc, "EarTrumpet.exe", p.family); err != nil {
						return "", err
					}
					return fmt.Sprintf("已确认 PID %d 退出", proc.PID), nil
				})
			}
			return
		}
		for _, proc := range scan.value {
			if gxui.Button(c.KeyInt(int(proc.PID)), fmt.Sprintf("退出直装版 · PID %d", proc.PID), gxui.ButtonInline).DestructiveOutline().Disabled(blocked || stop.done != nil).Clicked() {
				target = &proc
			}
		}
		if gxui.Button(c.Key("rescan-process"), "刷新运行状态", gxui.ButtonToolbar).Outline().Disabled(blocked || scan.done != nil || stop.done != nil).Clicked() {
			refresh()
		}
	}
}
