package main

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"guixu/internal/environment/aidata"
	gx "guixu/internal/ui"
)

func aiDataCards(inv *app.Invalidator, inspect func(context.Context, string) (aidata.Report, error), open func(string)) func(ui.C, string, bool) {
	type result struct {
		tree aiDataTree
		at   time.Time
		err  error
	}
	type panel struct {
		current   result
		pending   <-chan result
		copied    string
		copyErr   bool
		collapsed map[string]bool
	}
	panels := make(map[string]*panel)
	start := func(id string, p *panel) {
		// At most one scan per tool, even when switching tabs during a scan.
		done := make(chan result, 1)
		p.pending = done
		p.copied, p.copyErr = "", false
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
			defer cancel()
			report, err := inspect(ctx, id)
			done <- result{tree: newAIDataTree(report.Rows), at: time.Now(), err: err}
			inv.Invalidate()
		}()
	}

	return func(c ui.C, id string, activated bool) {
		if !aidata.Supported(id) {
			return
		}
		p := panels[id]
		if p == nil {
			p = new(panel)
			panels[id] = p
			activated = true
		}
		select {
		case p.current = <-p.pending:
			p.pending = nil
		default:
		}
		if activated && p.pending == nil {
			start(id, p)
		}

		k := c.Key("ai-data:" + id)
		gx.Card(k).Children(func() {
			k := c
			tree := p.current.tree
			ui.Flow(k.Key("heading")).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(k, "数据目录一览").Bold().FontSize(c.Theme().Metrics.ScaledText(17))
				if gx.Button(k.Key("refresh"), "刷新统计", gx.ButtonInline).Disabled(p.pending != nil).Clicked() {
					start(id, p)
				}
				if !p.current.at.IsZero() {
					ui.Text(k, "统计于 "+p.current.at.Format("2006-01-02 15:04:05")).Muted().FontSize(c.Theme().Metrics.ScaledText(12))
				}
				if p.pending != nil {
					ui.Text(k, "正在统计数据目录…").Muted().FontSize(c.Theme().Metrics.ScaledText(12))
				}
			})
			if err := p.current.err; p.pending == nil && err != nil {
				// Do not show raw filesystem errors; they may name children of
				// a known directory that shouldn't be listed in this panel.
				message := "数据目录未能完整检查，请刷新统计重试。"
				switch {
				case errors.Is(err, context.DeadlineExceeded):
					message = "数据目录统计超时，请刷新统计重试。"
				case errors.Is(err, fs.ErrPermission):
					message = "部分位置无法访问，请检查权限后刷新统计。"
				}
				ui.Wrap(k.Key("error"), message).FillWidth().Color(c.Theme().WarningColor())
			} else if p.pending == nil && len(tree.roots) == 0 {
				ui.Wrap(k.Key("empty"), "未找到此工具已知的数据目录或文件。若刚安装，可在首次使用后刷新统计。").FillWidth().Muted()
			}
			if len(tree.roots) == 0 {
				return
			}
			ui.Wrap(k, "只统计大小，不读取内容；父子目录的大小不要相加。").FillWidth().Muted()
			ui.Wrap(k, "清理提示仅针对有文件、且已完整统计的缓存和日志。请退出对应工具后按需手动处理；删除日志会失去排查记录。归墟不会删除文件。").FillWidth().Muted()
			var draw func([]int, string, string)
			draw = func(nodes []int, parent, prefix string) {
				for n, index := range nodes {
					entry := tree.rows[index]
					children := tree.children[index]
					name, purpose := entry.Path, entry.Label
					branch, next := "", ""
					if parent != "" {
						name, _ = filepath.Rel(parent, entry.Path)
						if _, detail, ok := strings.Cut(purpose, " · "); ok {
							purpose = detail
						}
						branch, next = prefix+"├─", prefix+"│  "
						if n == len(nodes)-1 {
							branch, next = prefix+"└─", prefix+"   "
						}
					}
					if entry.IsDir && !strings.HasSuffix(name, `\`) {
						name += `\`
					}
					row := gx.StorageTreeRow{Branch: branch, Name: name, Purpose: purpose, Bytes: entry.Bytes, Files: entry.Files,
						Measured: true, Partial: entry.Coverage&^aidata.ScanSkippedSpecial != 0}
					row.Draw(k.Key(entry.Path), func() {
						aiDataCoverage(k, entry.Coverage)
						if p.pending == nil && p.current.err == nil && entry.CleanupCandidate && entry.Files > 0 && entry.Coverage == 0 && len(children) == 0 {
							gx.Badge(k, "推荐清理", gx.BadgeAccent)
						}
						if len(children) > 0 {
							label := "收起"
							if p.collapsed[entry.Path] {
								label = "展开"
							}
							if gx.Button(k.Key("toggle"), label, gx.ButtonInline).Ghost().Clicked() {
								if p.collapsed[entry.Path] {
									delete(p.collapsed, entry.Path)
								} else {
									if p.collapsed == nil {
										p.collapsed = make(map[string]bool)
									}
									p.collapsed[entry.Path] = true
								}
							}
						}
						ui.Row(k.Key("file-actions")).Gap(4).Items(ui.Center).Children(func() {
							if gx.Button(k.Key("open"), "打开目录", gx.ButtonInline).Ghost().Tooltip(entry.Path).Clicked() {
								target := entry.Path
								if !entry.IsDir {
									target = filepath.Dir(target)
								}
								open(target)
							}
							if gx.Button(k.Key("copy"), "复制路径", gx.ButtonInline).Ghost().Tooltip(entry.Path).Clicked() {
								p.copied, p.copyErr = entry.Path, ui.SetClipboardText(entry.Path) != nil
							}
						})
						if p.copied == entry.Path {
							if p.copyErr {
								ui.Text(k, "复制路径失败").Color(c.Theme().Danger)
							} else {
								ui.Text(k, "路径已复制").Muted()
							}
						}
					})
					if len(children) > 0 && !p.collapsed[entry.Path] {
						draw(children, entry.Path, next)
					}
				}
			}
			draw(tree.roots, "", "")
		})
	}
}

type aiDataTree struct {
	rows     []aidata.Row
	roots    []int
	children [][]int
}

// Use the nearest reported ancestor, not the order or labels of discovery.
func newAIDataTree(rows []aidata.Row) aiDataTree {
	tree := aiDataTree{rows: rows, children: make([][]int, len(rows))}
	dirs := make(map[string]int, len(rows))
	for i, row := range rows {
		if row.IsDir {
			dirs[strings.ToUpper(row.Path)] = i
		}
	}
	for i, row := range rows {
		path := row.Path
		for {
			parent := filepath.Dir(path)
			if parent == path {
				tree.roots = append(tree.roots, i)
				break
			}
			if j, ok := dirs[strings.ToUpper(parent)]; ok {
				tree.children[j] = append(tree.children[j], i)
				break
			}
			path = parent
		}
	}
	return tree
}

func aiDataCoverage(c ui.C, coverage aidata.ScanCoverage) {
	if coverage&aidata.ScanSkippedSpecial != 0 {
		gx.Badge(c, "已跳过链接或特殊项", gx.BadgeNeutral)
	}
	if coverage&aidata.ScanLimited != 0 {
		gx.Badge(c, "达到扫描上限", gx.BadgeWarning)
	}
	if coverage&aidata.ScanInterrupted != 0 {
		gx.Badge(c, "扫描中断", gx.BadgeWarning)
	}
	if coverage&aidata.ScanUnreadable != 0 {
		gx.Badge(c, "部分内容无法读取", gx.BadgeWarning)
	}
}
