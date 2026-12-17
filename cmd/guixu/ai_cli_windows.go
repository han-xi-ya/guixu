package main

import (
	"context"
	"path/filepath"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"guixu/internal/dataroot"
	"guixu/internal/environment/aidata"
	"guixu/internal/environment/detect"
	"guixu/internal/environment/standalone"
	"guixu/internal/platform/windows/procexec"
	"guixu/internal/spec"
	gx "guixu/internal/ui"
)

type aiCLITab struct{ id, label string }

var aiCLITabs = []aiCLITab{{detect.ToolOmp, "Oh My Pi"}, {"claude", "Claude Code"}, {"codex", "Codex"}}

var aiCLITabIcons = [...]gfx.Icon{
	{ViewBox: 24, Stroke: 2, Commands: []gfx.PathCommand{
		gfx.MoveTo(4, 7), gfx.LineTo(20, 7), gfx.MoveTo(9, 7), gfx.LineTo(7, 18),
		gfx.MoveTo(15, 7), gfx.LineTo(15, 15), gfx.QuadTo(15, 19, 19, 17),
	}},
	{ViewBox: 24, Stroke: 2, Commands: []gfx.PathCommand{
		gfx.MoveTo(12, 3), gfx.LineTo(12, 21), gfx.MoveTo(3, 12), gfx.LineTo(21, 12),
		gfx.MoveTo(6, 6), gfx.LineTo(18, 18), gfx.MoveTo(6, 18), gfx.LineTo(18, 6),
	}},
	{ViewBox: 24, Stroke: 2, Commands: []gfx.PathCommand{
		gfx.MoveTo(8, 6), gfx.LineTo(3, 12), gfx.LineTo(8, 18),
		gfx.MoveTo(16, 6), gfx.LineTo(21, 12), gfx.LineTo(16, 18),
	}},
}

func aiCLITabIcon(index int) gfx.Icon   { return aiCLITabIcons[index] }
func aiCLITabLabel(tab aiCLITab) string { return tab.label }

func newAICLIView(inv *app.Invalidator, inTerminal func(string, string)) func(ui.C) {
	return aiCLIView(inv, detect.RunOne, environmentLinks{directory: procexec.OpenDirectory, website: app.OpenURL, inTerminal: inTerminal}, standalone.New(dataroot.Root()), newNPMManager(), windowsOMPPath())
}

func standaloneTool(id string) bool {
	_, ok := standalone.Lookup(id)
	return ok
}

type environmentLinkResult struct {
	err error
	ok  string
}

// Shell activation can pump Windows messages; never call it while declaring a frame.
func environmentLinkWorker(inv *app.Invalidator) (func(func(string) error, string, string), func() (environmentLinkResult, bool)) {
	done := make(chan environmentLinkResult, 1)
	busy := false
	return func(open func(string) error, target, success string) {
			if busy || open == nil {
				return
			}
			busy = true
			go func() { done <- environmentLinkResult{open(target), success}; inv.Invalidate() }()
		}, func() (environmentLinkResult, bool) {
			select {
			case r := <-done:
				busy = false
				return r, true
			default:
				return environmentLinkResult{}, false
			}
		}
}

func aiCLIView(inv *app.Invalidator, detectOne func(context.Context, string) (detect.ToolInfo, error), links environmentLinks, manager standaloneCLI, npm npmCLI, ompPath *ompPathStore) func(ui.C) {
	type probe struct {
		row detect.ToolInfo
		err error
	}
	pending := make(map[string]bool, len(aiCLITabs))
	rows := make(map[string]probe, len(aiCLITabs))
	done := make(chan probe, len(aiCLITabs))
	selected := aiCLITabs[0]
	var activeID string
	var notice string
	var failed bool
	refresh := func(id string) {
		if pending[id] {
			return
		}
		pending[id] = true
		go func() {
			row, err := detectOne(context.Background(), id)
			row.Name = id
			done <- probe{row, err}
			inv.Invalidate()
		}()
	}
	drawInstall, invalidateInstall := nativeCLICards(inv, manager, npm, refresh, ompPath, links.inTerminal)
	openLink, receiveLink := environmentLinkWorker(inv)
	drawData := aiDataCards(inv, aidata.Inspect, func(path string) { openLink(links.directory, path, "") })
	return func(c ui.C) {
		for more := true; more; {
			select {
			case r := <-done:
				rows[r.row.Name] = r
				delete(pending, r.row.Name)
				if invalidateInstall != nil {
					invalidateInstall()
				}
			default:
				more = false
			}
		}
		if r, ok := receiveLink(); ok {
			notice, failed = r.ok, r.err != nil
			if failed {
				notice = r.err.Error()
			}
		}
		shell := gx.PageShell{
			ID: spec.FeatureAICLI, Title: "AI 命令行", Tab: &activeID,
			Summary: "管理命令行安装和本机数据目录。",
			Logo:    func(c ui.C) { gx.Logo(c, spec.FeatureAICLI, 32) },
			Toolbar: func(c ui.C) {
				ui.Column(c.Key("ai-cli-toolbar")).FillWidth().Shrink(0).PadY(4).Children(func() {
					ui.Tabs(c.Key("ai-cli-tools"), &selected, aiCLITabs, aiCLITabLabel).
						TabIcons(aiCLITabIcon).MaxWidth(460).FillWidth()
				})
				activeID = selected.id
			},
			Scroll: func(string) string { return "滚动 AI 命令行详情" },
		}
		previous := activeID
		shell.View(c, func(id string) {
			r, ready := rows[id]
			if !ready {
				refresh(id)
			}
			k := c.Key(id)
			gx.SectionCard(k, "安装管理", func() {
				if id == detect.ToolOmp && ompPath != nil && drawInstall != nil {
					ui.Flow(k.Key("omp-actions")).Gap(6).Children(func() {
						if ui.Button(c.Key("refresh"), "重新检测").Small().Outline().Disabled(pending[id]).Clicked() {
							refresh(id)
						}
						if links.website != nil && ui.Button(c.Key("site"), "官方网站").Small().Ghost().Clicked() {
							openLink(links.website, detect.EnvSites[id], "已打开官方网站")
						}
					})
					if ready {
						drawInstall(k, id, r.row)
					} else {
						ui.Text(c, "正在检测 omp…").Muted()
					}
					return
				}
				switch {
				case pending[id]:
					ui.Wrap(c, "正在检测当前命令…").Muted()
				case r.err != nil:
					ui.Wrap(c, "检测失败："+r.err.Error()).Color(c.Theme().Danger)
				case r.row.Path == "":
					ui.Wrap(c, "PATH 中未找到 "+id+" 命令。").Muted()
				default:
					version := r.row.Version
					if version == "" {
						version = "版本未确认"
					}
					ui.Flow(c.Key("current")).FillWidth().Gap(8).Items(ui.Center).Children(func() {
						ui.Text(c, "当前命令").Bold()
						gx.Badge(c, version, gx.BadgeAccent)
					})
					ui.Text(c, r.row.Path).Mono().Ellipsis().FillWidth().Muted()
				}
				if r.row.Hint != "" && r.row.Status != detect.StatusMissing {
					ui.Wrap(c, r.row.Hint).Muted()
				}
				ui.Flow(c.Key("actions")).Gap(6).Children(func() {
					if ui.Button(c.Key("refresh"), "重新检测").Small().Outline().Disabled(pending[id]).Clicked() {
						refresh(id)
					}
					if r.row.Path != "" {
						if links.directory != nil && ui.Button(c.Key("directory"), "打开命令目录").Small().Ghost().Clicked() {
							openLink(links.directory, filepath.Dir(r.row.Path), "已打开命令目录")
						}
						if ui.Button(c.Key("copy"), "复制路径").Small().Ghost().Clicked() {
							notice, failed = "路径已复制", false
							if err := ui.SetClipboardText(r.row.Path); err != nil {
								notice, failed = "复制路径失败："+err.Error(), true
							}
						}
					}
					if links.website != nil && ui.Button(c.Key("site"), "官方网站").Small().Ghost().Clicked() {
						openLink(links.website, detect.EnvSites[id], "已打开官方网站")
					}
				})
				if drawInstall != nil && ready {
					ui.Divider(k.Key("install-divider")).FillWidth()
					drawInstall(k, id, r.row)
				}
			})
			if links.directory != nil {
				drawData(k, id, id != previous)
			}
			if notice != "" {
				line := ui.Wrap(c, notice)
				if failed {
					line.Color(c.Theme().Danger)
				} else {
					line.Muted()
				}
			}
		})
	}
}
