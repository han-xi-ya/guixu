package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"guixu/internal/environment/detect"
	"guixu/internal/environment/standalone"
	gx "guixu/internal/ui"
)

func ompPathCard(inv *app.Invalidator, store *ompPathStore, manager standaloneCLI) (func(ui.C, standalone.Installed, detect.ToolInfo, bool) (bool, []cliOrigin), func()) {
	type result struct {
		status      ompPathStatus
		origins     []cliOrigin
		plan        ompPathPlan
		err, notice error
	}
	const (
		idle = iota
		checking
		previewing
		applying
	)
	done := make(chan result, 1)
	var status ompPathStatus
	var origins []cliOrigin
	var statusErr error
	var pending *ompPathPlan
	var message string
	var failed, undo bool
	work, dirty := idle, true
	start := func(phase int, run func() result) {
		work = phase
		go func() {
			done <- run()
			inv.Invalidate()
		}()
	}
	draw := func(c ui.C, installed standalone.Installed, detected detect.ToolInfo, blocked bool) (bool, []cliOrigin) {
		select {
		case r := <-done:
			switch work {
			case checking:
				status, statusErr, origins = r.status, r.err, r.origins
			case previewing:
				if r.err == nil {
					pending = &r.plan
				} else {
					message, failed, dirty = r.err.Error(), true, true
				}
			case applying:
				dirty = true
				switch {
				case r.err != nil:
					message, failed = r.err.Error(), true
				case r.notice != nil:
					message = "用户 PATH 已保存，但环境通知发送失败。请注销后重新登录再验证。"
				default:
					message = "用户 PATH 已保存。请完全退出终端再打开，用 where.exe omp 验证。"
				}
			}
			work = idle
		default:
		}
		if dirty && work == idle && pending == nil {
			dirty = false
			start(checking, func() result {
				s, err := store.status()
				rows := cliOrigins(detect.ToolOmp, detected.Path, installed.Path, s.paths...)
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				for i := range rows {
					row := &rows[i]
					switch {
					case row.managed:
						row.version = installed.Version
					case row.version != "": // npm manifest already supplied it.
					case row.current && detected.Version != "":
						row.version = detected.Version
					case strings.EqualFold(filepath.Ext(row.path), ".exe") && ctx.Err() == nil:
						row.version = detect.OMPVersionAt(ctx, row.path)
					}
				}
				return result{status: s, origins: rows, err: err}
			})
		}

		managedDefault := cliSamePath(status.path, installed.Path)
		conflict := status.system && installed.Path != "" && !managedDefault
		ui.Column(c.Key("terminal-default")).FillWidth().Pad(10).Gap(6).Radius(8).Background(c.Theme().Muted).Children(func() {
			ui.Flow(c.Key("status")).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "终端默认 omp").Bold()
				switch {
				case work == checking:
					gx.Badge(c, "正在检查 PATH", gx.BadgeNeutral)
				case statusErr != nil:
					gx.Badge(c, "无法确认", gx.BadgeWarning)
				case managedDefault:
					gx.Badge(c, "归墟独立版 · "+ompVersionLabel(installed.Version), gx.BadgeAccent)
				case status.path != "":
					for _, row := range origins {
						if cliSamePath(row.path, status.path) {
							gx.Badge(c, ompOriginLabel(row)+" · "+ompVersionLabel(row.version), gx.BadgeAccent)
							break
						}
					}
				default:
					gx.Badge(c, "PATH 未找到 omp", gx.BadgeNeutral)
				}
			})
			if work != checking {
				if statusErr != nil {
					ui.Wrap(c, statusErr.Error()).FillWidth().Color(c.Theme().WarningColor())
				} else if status.path != "" {
					ui.Text(c, status.path).FillWidth().Mono().Ellipsis()
					scope := "用户 PATH"
					if status.system {
						scope = "系统 PATH 优先"
					}
					if status.owned && managedDefault && !status.system {
						scope += " · 已切换到归墟独立版"
					}
					ui.Text(c, scope).Muted()
				}
			}
			if status.receiptErr != nil {
				ui.Wrap(c, "无法读取切换记录："+status.receiptErr.Error()).FillWidth().Color(c.Theme().Danger)
			}
			if pending != nil {
				p := *pending
				label := "确认设为默认"
				if undo {
					label = "确认移除 PATH 条目"
					ui.Wrap(c, "只移除归墟为独立版添加的用户 PATH 条目，不卸载任何版本。移除后，终端按剩余 PATH 查找 omp。").FillWidth()
				} else {
					ui.Text(c, "切换目标：归墟独立版 · "+ompVersionLabel(installed.Version)).Bold()
					ui.Text(c, p.target).FillWidth().Mono().Ellipsis()
					ui.Wrap(c, "只调整当前用户的 PATH，旧版、配置和会话不变。").FillWidth().Muted()
				}
				ui.Flow(c.Key("confirm-actions")).Gap(6).Children(func() {
					if ui.Button(c.Key("confirm-path"), label).Small().Disabled(blocked).Clicked() {
						pending, message, failed = nil, "", false
						isUndo := undo
						start(applying, func() result {
							if !isUndo {
								current, err := manager.Inspect(detect.ToolOmp)
								if err != nil {
									return result{err: err}
								}
								if !cliSamePath(current.Path, p.target) {
									return result{err: errors.New("归墟管理的 omp 已变更，请重新预览")}
								}
							}
							err, notice := store.apply(p, isUndo)
							return result{err: err, notice: notice}
						})
					}
					if ui.Button(c.Key("cancel-path"), "取消切换").Small().Ghost().Clicked() {
						pending = nil
					}
				})
				return
			}
			if work == previewing || work == applying {
				ui.Text(c, "正在检查或更新用户 PATH…").Muted()
				return
			}
			if message != "" {
				line := ui.Wrap(c, message).FillWidth()
				if failed {
					line.Color(c.Theme().Danger)
				} else {
					line.Muted()
				}
			} else if conflict {
				ui.Wrap(c, "系统 PATH 中已有另一份 omp，只调整用户 PATH 无法切换。").FillWidth().Muted()
			} else if status.owned {
				ui.Wrap(c, "卸载归墟独立版前，请先移除归墟添加的 PATH 条目。").FillWidth().Muted()
			} else {
				ui.Wrap(c, "按 Windows 保存的 PATH 判断；已打开的终端可能仍用旧版。").FillWidth().Muted()
			}
			if status.receiptErr != nil || work != idle {
				return
			}
			label := "设为默认 omp"
			if status.owned {
				label = "移除归墟 PATH 条目"
			} else if installed.Path == "" || managedDefault || conflict || statusErr != nil {
				return
			}
			if ui.Button(c.Key("preview-path"), label).Small().Outline().Disabled(blocked).Clicked() {
				undo, message, failed = status.owned, "", false
				isUndo := undo
				start(previewing, func() result {
					p, err := store.preview(installed.Path, isUndo)
					return result{plan: p, err: err}
				})
			}
		})
		ui.Flow(c.Key("inventory-heading")).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, "本机安装").Bold()
			if work == checking {
				ui.Text(c, "正在检测版本…").Muted()
			} else {
				gx.Badge(c, fmt.Sprintf("已发现 %d 份", len(origins)), gx.BadgeNeutral)
			}
		})
		if work != checking {
			for _, row := range origins {
				ui.Column(c.Key(row.path)).FillWidth().Gap(3).PadY(4).Children(func() {
					ui.Flow(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
						ui.Text(c, ompOriginLabel(row)).Bold()
						gx.Badge(c, ompVersionLabel(row.version), gx.BadgeNeutral)
						if statusErr == nil && cliSamePath(row.path, status.path) {
							gx.Badge(c, "终端默认", gx.BadgeAccent)
						}
					})
					ui.Text(c, row.path).FillWidth().Mono().Ellipsis().Muted()
				})
			}
		}
		return work != idle || pending != nil || status.owned || status.receiptErr != nil, origins
	}
	return draw, func() { dirty = true }
}

func ompOriginLabel(row cliOrigin) string {
	if row.managed {
		return "归墟独立版"
	}
	if row.kind == cliBinary {
		return "外部独立版"
	}
	if row.kind == cliUnknown {
		return "外部安装 · 来源未确认"
	}
	return row.kind
}

func ompVersionLabel(version string) string {
	if version == "" {
		return "版本未确认"
	}
	return version
}
