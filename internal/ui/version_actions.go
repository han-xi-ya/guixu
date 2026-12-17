package ui

import (
	"context"
	"errors"
	"github.com/vivaui/viva/ui"
	"guixu/internal/spec"
)

// Run completes on the UI thread. Uninstall is dispatched only after confirmation.
type VersionActions struct {
	Run         func(id, version string, uninstall bool, variant spec.PackageVariant, replace bool, transfer *DownloadProgress, done func(error))
	OpenRelease func(string) error
}

func (m *Model) SetVersionActions(actions VersionActions) { m.versionActions = actions }

func (m *Model) versionList(c ui.C, id string, state *remoteVersionsState) {
	t := VersionTable{Rows: state.Rows, Source: state.Source, FetchErr: state.FetchErr, Notice: state.Notice,
		FetchedAt: state.FetchedAt, FromCache: state.FromCache, Loading: state.loading}
	run := func(v string, uninstall bool, variant spec.PackageVariant, replace bool) {
		if m.versionBusy || state.loading {
			return
		}
		m.versionBusy = true
		state.confirmVersion = ""
		action := "安装"
		if uninstall {
			action = "卸载"
		} else if replace {
			action = "切换安装包"
		}
		target := id + " " + v
		state.operationText = "正在" + action + "：" + target
		if !uninstall {
			state.transfer = new(DownloadProgress)
			state.transfer.ctx, state.transfer.cancel = context.WithCancel(context.Background())
		}
		m.versionActions.Run(id, v, uninstall, variant, replace, state.transfer, func(err error) {
			if state.transfer != nil && state.transfer.cancel != nil {
				state.transfer.cancel()
			}
			state.transfer = nil
			m.versionBusy = false
			if errors.Is(err, context.Canceled) {
				state.operationText = "已取消安装：" + target
			} else if err != nil {
				state.operationText = action + "失败：" + target + " · " + err.Error()
			} else {
				state.operationText = action + "完成：" + target
			}
			m.reloadLedger()
			m.remoteVersions(id, true)
		})
	}
	if m.versionActions.Run != nil && !m.versionBusy && !state.loading {
		if v := state.confirmVersion; v != "" {
			ui.Wrap(c, "卸载 "+id+" "+v+"？将删除该版本目录；若只剩一个版本，下次启动将自动使用它。")
			ui.Row(c).Gap(space8).Children(func() {
				if button(c.Key("cancel-remove"), "取消", buttonInline).Clicked() {
					state.confirmVersion = ""
				}
				if button(c.Key("confirm-remove"), "确认卸载", buttonInline).DestructiveOutline().Clicked() {
					run(v, true, "", false)
				}
			})
		} else {
			t.OnInstall = func(v string) { run(v, false, "", false) }
			t.OnPackage = func(v string, variant spec.PackageVariant, replace bool) { run(v, false, variant, replace) }
			t.OnUninstall = func(v string) { state.confirmVersion = v }
		}
	}
	if m.versionActions.OpenRelease != nil {
		t.OnOpenURL = func(url string) {
			if err := m.versionActions.OpenRelease(url); err != nil {
				state.operationText = "无法打开发布页：" + err.Error()
			}
		}
	}
	if state.operationText != "" {
		ui.Text(c, state.operationText)
	}
	state.transfer.View(c)
	if p := state.transfer; p != nil && p.cancel != nil && button(c.Key("cancel-download"), "取消下载", buttonInline).Clicked() {
		p.cancel()
		p.cancel = nil
		state.operationText = "已请求取消，等待当前步骤结束"
	}
	t.content(c, func() {
		if m.remoteLoader != nil && button(c.Key("refresh"), "刷新版本列表", buttonToolbar).Disabled(state.loading || m.versionBusy).Clicked() {
			state.confirmVersion = ""
			m.remoteVersions(id, true)
		}
	})
}
