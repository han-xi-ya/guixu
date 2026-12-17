package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"guixu/internal/environment/detect"
	"guixu/internal/environment/standalone"
	"guixu/internal/ledger"
)

type standaloneCLI interface {
	Inspect(id string) (standalone.Installed, error)
	Preview(context.Context, string, standalone.Action) (standalone.Plan, error)
	Apply(context.Context, standalone.Plan, func(int64, int64)) error
	Launch(id string) error
}

type cliSnapshot struct {
	installed standalone.Installed
	err       error
}

type cliResult struct {
	plan *standalone.Plan
	err  error
}

type cliTransfer struct{ done, total int64 }

func nativeCLICards(inv *app.Invalidator, manager standaloneCLI, npm npmCLI, changed func(string), ompPath *ompPathStore, inTerminal func(string, string)) (func(ui.C, string, detect.ToolInfo), func()) {
	if manager == nil {
		return nil, nil
	}
	states := make(map[string]cliSnapshot, 3)
	origins := make(map[string][]cliOrigin, 3)
	notes := make(map[string]cliResult, 3)
	results := make(chan cliResult, 1)
	progress := make(chan cliTransfer, 1)
	var transfer cliTransfer
	var current string
	var action standalone.Action
	var pending *standalone.Plan
	var working bool
	var cancel context.CancelFunc
	npmCard, npmBusy := npmCards(inv, npm, changed)
	var pathCard func(ui.C, standalone.Installed, detect.ToolInfo, bool) (bool, []cliOrigin)
	var refreshPath func()
	if ompPath != nil {
		pathCard, refreshPath = ompPathCard(inv, ompPath, manager)
	}
	inspect := func(id string) {
		installed, err := manager.Inspect(id)
		states[id] = cliSnapshot{installed, err}
	}
	refresh := func() {
		clear(states)
		clear(origins)
		if refreshPath != nil {
			refreshPath()
		}
	}
	begin := func(id string, next standalone.Action) {
		working, current, action = true, id, next
		transfer = cliTransfer{}
		delete(notes, id)
		go func() {
			ctx, stop := context.WithTimeout(context.Background(), 45*time.Second)
			defer stop()
			p, err := manager.Preview(ctx, id, next)
			results <- cliResult{plan: &p, err: err}
			inv.Invalidate()
		}()
	}
	apply := func(p standalone.Plan) {
		pending, working, transfer = nil, true, cliTransfer{}
		ctx, stop := context.WithCancel(context.Background())
		cancel = stop
		go func() {
			defer stop()
			last := time.Time{}
			err := manager.Apply(ctx, p, func(done, total int64) {
				if done != total && time.Since(last) < 120*time.Millisecond {
					return
				}
				last = time.Now()
				select {
				case <-progress:
				default:
				}
				select {
				case progress <- cliTransfer{done, total}:
					inv.Invalidate()
				default:
				}
			})
			results <- cliResult{err: err}
			inv.Invalidate()
		}()
	}
	draw := func(c ui.C, id string, detected detect.ToolInfo) {
		if _, supported := standalone.Lookup(id); !supported {
			return
		}
		select {
		case p := <-progress:
			transfer = p
		default:
		}
		select {
		case r := <-results:
			working, cancel = false, nil
			if r.plan != nil && r.err == nil {
				pending = r.plan
			} else {
				notes[current] = r
				inspect(current)
				delete(origins, current)
				if current == detect.ToolOmp && refreshPath != nil {
					refreshPath()
				}
				current = ""
			}
		default:
		}
		if _, ok := states[id]; !ok {
			inspect(id)
		}
		state := states[id]
		showOMP := id == detect.ToolOmp && pathCard != nil
		if _, ok := origins[id]; !ok && !showOMP {
			origins[id] = cliOrigins(id, detected.Path, state.installed.Path)
		}
		key := c.Key("standalone")
		ui.Column(key).FillWidth().Gap(6).Children(func() {
			blocked := working || pending != nil || npmBusy()
			pathBlocked := false
			rows := origins[id]
			if showOMP {
				pathBlocked, rows = pathCard(key, state.installed, detected, blocked || state.err != nil)
				ui.Divider(key).FillWidth()
			} else if len(rows) > 0 {
				ui.Text(key, "已发现的安装").Bold()
			}
			if !showOMP {
				for _, origin := range rows {
					title := origin.kind
					if origin.current {
						title += " · 当前命令"
					}
					if origin.managed {
						title += " · 归墟管理 · " + state.installed.Version
					}
					ui.Wrap(key, title)
					if !origin.current {
						ui.Wrap(key, origin.path).Mono().Muted()
					}
				}
			}
			if npmCard != nil {
				npmCard(key, id, rows, blocked || (showOMP && len(rows) == 0 && pathBlocked))
			}
			if state.err != nil {
				ui.Wrap(key, "归墟管理的安装状态无法确认："+state.err.Error()).Color(c.Theme().Danger)
			}
			if r, ok := notes[id]; ok {
				switch {
				case errors.Is(r.err, context.Canceled):
					ui.Wrap(key, "已取消下载或准备操作。").Muted()
				case r.err != nil:
					ui.Wrap(key, r.err.Error()).Color(c.Theme().Danger)
				case state.installed.Path != "":
					ui.Wrap(key, "操作完成 · 独立二进制 "+state.installed.Version).Color(c.Theme().Success)
				default:
					ui.Wrap(key, "已卸载归墟管理的二进制，用户数据未改动。").Color(c.Theme().Success)
				}
			}
			if current == id && working {
				if transfer.total > 0 {
					ui.Progress(key, float32(transfer.done)/float32(transfer.total)).FillWidth()
					ui.Text(key, ledger.SizeText(transfer.done)+" / "+ledger.SizeText(transfer.total)).Muted()
				} else {
					ui.Progress(key, 0).FillWidth().Indeterminate()
				}
				ui.Wrap(key, "正在准备或执行"+string(action)+"…").Muted()
				if action != standalone.Uninstall && cancel != nil && ui.Button(key.Key("cancel-download"), "取消下载或准备").Outline().Small().Clicked() {
					cancel()
					cancel = nil
				}
				return
			}
			if current == id && pending != nil {
				p := *pending
				switch p.Action {
				case standalone.Uninstall:
					ui.Wrap(key, "卸载 "+p.Tool.Name+" "+p.Current.Version+"？只删除归墟管理的这份独立二进制，不删除账户配置或会话。\n位置："+p.Dir)
				default:
					version := p.Target.Version
					if p.Current.Version != "" {
						version = p.Current.Version + " → " + version
					}
					ui.Wrap(key, fmt.Sprintf("%s %s %s（%s）\n来源：%s\n位置：%s\n不会修改 PATH。", p.Action, p.Tool.Name, version, ledger.SizeText(p.Target.Asset.Size), p.Tool.Source, p.Dir))
				}
				ui.Flow(key).Gap(6).Children(func() {
					confirm := ui.Button(key.Key("confirm"), "确认"+string(p.Action)).Small()
					if p.Action == standalone.Uninstall {
						confirm.DestructiveOutline()
					}
					if confirm.Clicked() {
						apply(p)
					}
					if ui.Button(key.Key("cancel"), "取消").Outline().Small().Clicked() {
						pending, current = nil, ""
					}
				})
				return
			}
			if state.err != nil {
				return
			}
			ui.Flow(key).Gap(6).Children(func() {
				if inTerminal != nil && (detected.Path != "" || state.installed.Path != "") && ui.Button(key.Key("launch-inside"), "在内置终端打开").Small().Outline().Disabled(blocked).Tooltip("按 Windows 保存的 PATH 打开，不一定是归墟安装的版本").Clicked() {
					tool, _ := standalone.Lookup(id)
					c.After(func() { inTerminal(id, tool.Name) })
				}
				if state.installed.Path == "" {
					label := "安装独立二进制"
					if len(rows) > 0 {
						label = "另装独立二进制"
					}
					if ui.Button(key.Key("install"), label).Outline().Small().Disabled(blocked).Clicked() {
						begin(id, standalone.Install)
					}
					return
				}
				if ui.Button(key.Key("launch"), "打开独立版").Small().Disabled(blocked).Clicked() {
					if err := manager.Launch(id); err != nil {
						notes[id] = cliResult{err: err}
					}
				}
				if ui.Button(key.Key("upgrade"), "检查独立版更新").Outline().Small().Disabled(blocked).Clicked() {
					begin(id, standalone.Upgrade)
				}
				if ui.Button(key.Key("uninstall"), "卸载独立版").DestructiveOutline().Small().Disabled(blocked || pathBlocked).Clicked() {
					begin(id, standalone.Uninstall)
				}
			})
		})
	}
	return draw, refresh
}
