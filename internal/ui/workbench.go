package ui

import (
	"fmt"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"guixu/internal/spec"
)

type workbenchCheck struct {
	version string
	message string
	kind    string // available/none/fail/other（装配层给的封闭词表，屏面只分档计数）
}

func (m *Model) checkWorkbenchUpdates() {
	m.moduleCatalogSelected, m.workbenchQuery, m.workbenchFilter = false, "", "已托管"
	targets := make(map[string]string, m.hostedCount)
	m.updateChecks = make(map[string]workbenchCheck, m.hostedCount)
	for id, e := range m.own.Entries {
		if e != nil && len(e.Versions) != 0 {
			targets[id] = e.ActiveVersion
			m.updateChecks[id] = workbenchCheck{version: e.ActiveVersion, message: "等待检测"}
		}
	}
	m.updatePending = len(targets)
	if m.updatePending != 0 {
		m.OnCheckUpdates(targets, func(id, message, kind string) {
			result := m.updateChecks[id]
			result.message, result.kind = message, kind
			m.updateChecks[id] = result
			m.updatePending--
		})
	}
}

func (m *Model) AddApplicationPage(item NavItem) { m.externalPages = append(m.externalPages, item) }

// FocusWorkbenchSearch focuses the catalog input the next time the workbench is drawn.
func (m *Model) FocusWorkbenchSearch() { m.focusWorkbenchSearch = true }

// batchTools 是软件管理筛选行右端的批量动作组：检测/升级/清理三钮 + 检测进度 +
// 检测汇总与续动入口。回调没接线的件整件不画（红线 A3）。
func (m *Model) batchTools(c ui.C) {
	if m.OnCheckUpdates == nil && m.OnUpgradeHosted == nil && m.OnPruneHosted == nil {
		return
	}
	ui.Flow(c.Key("batch-tools")).Gap(space8).Items(ui.Center).Children(func() {
		if m.OnCheckUpdates != nil {
			if button(c.Key("check-updates"), "检测更新", buttonToolbar).Outline().
				Disabled(m.own == nil || m.updatePending > 0).Clicked() {
				m.checkWorkbenchUpdates()
			}
			if m.updatePending > 0 {
				done, total := len(m.updateChecks)-m.updatePending, len(m.updateChecks)
				ui.Text(c, fmt.Sprintf("检测中 %d/%d", done, total)).Muted().
					FontSize(c.Theme().Metrics.ScaledText(font11))
				ui.Row(c.Key("check-track")).Width(88).Height(5).Shrink(0).Radius(radius6).Background(c.Theme().Muted).
					Children(func() {
						ui.Row(c).Width(88 * float32(done) / float32(total)).Height(5).Radius(radius6).
							Background(c.Theme().Accent)
					})
			} else if len(m.updateChecks) > 0 {
				// 检测汇总：按 kind 分档计数（回调送来的事实），可升级>0 直接给续动按钮。
				var avail, none, fail, other int
				for _, chk := range m.updateChecks {
					switch chk.kind {
					case "available":
						avail++
					case "none":
						none++
					case "fail":
						fail++
					default:
						other++
					}
				}
				if avail > 0 {
					ui.Text(c, fmt.Sprintf("可升级 %d", avail)).Color(c.Theme().Success).
						FontSize(c.Theme().Metrics.ScaledText(font11))
				}
				if none > 0 {
					ui.Text(c, fmt.Sprintf("最新 %d", none)).Muted().
						FontSize(c.Theme().Metrics.ScaledText(font11))
				}
				if fail > 0 {
					ui.Text(c, fmt.Sprintf("失败 %d", fail)).Color(c.Theme().Danger).
						FontSize(c.Theme().Metrics.ScaledText(font11))
				}
				if other > 0 {
					ui.Text(c, fmt.Sprintf("其他 %d", other)).Muted().
						FontSize(c.Theme().Metrics.ScaledText(font11))
				}
				if avail > 0 && m.OnUpgradeHosted != nil {
					if button(c.Key("upgrade-available"), fmt.Sprintf("升级这 %d 家", avail), buttonInline).Clicked() {
						m.startUpgradePreviewFor(m.updatableTargets())
					}
				}
			}
		}
		if m.OnUpgradeHosted != nil {
			if button(c.Key("upgrade-all"), "一键升级", buttonToolbar).Outline().
				Disabled(m.own == nil || m.hostedCount == 0).Clicked() {
				m.batchAction(true)
			}
		}
		if m.OnPruneHosted != nil {
			if button(c.Key("prune"), "清理旧版", buttonToolbar).Outline().
				Disabled(m.own == nil || m.hostedCount == 0).Clicked() {
				m.batchAction(false)
			}
		}
	})
}

// filterCount 数一个筛选档命中的行数（与列表渲染同一判据，钮上数字与点开所见必然一致）。
func (m *Model) filterCount(filter string) int {
	n := 0
	for i, row := range m.rows {
		if matchesWorkbenchFilter(filter, row, m.presence[m.rowIDs[i]]) {
			n++
		}
	}
	return n
}

func (m *Model) selectedWorkbenchFilter() string {
	if m.workbenchFilter != "" {
		return m.workbenchFilter
	}
	if m.hostedCount > 0 {
		return "已托管"
	}
	return "全部"
}

func isRunning(state string) bool {
	return strings.Contains(state, "运行中") || strings.Contains(state, "外部实例运行")
}

func matchesWorkbenchFilter(filter string, row []string, presence string) bool {
	switch filter {
	case "已托管":
		return row[1] != "未托管"
	case "运行中":
		return isRunning(presence)
	default:
		return true
	}
}

// Page displays the software catalog. The shell owns hosted-page navigation.
func (m *Model) Page(c ui.C, openHosted func(string)) {
	ui.Column(c.Key("workbench")).Fill().Gap(space12).Children(func() {
		open := func(id string) {
			for i, recent := range m.recentApplicationIDs {
				if recent == id {
					m.recentApplicationIDs = append(m.recentApplicationIDs[:i], m.recentApplicationIDs[i+1:]...)
					break
				}
			}
			m.recentApplicationIDs = append(m.recentApplicationIDs, id)
			if len(m.recentApplicationIDs) > 4 {
				m.recentApplicationIDs = m.recentApplicationIDs[1:]
			}
			openHosted(id)
		}
		var heading ui.Box
		if c.Bounds().Width < 560 {
			heading = ui.Column(c.Key("catalog-tools"))
		} else {
			heading = ui.Row(c.Key("catalog-tools")).Items(ui.Center)
		}
		heading.FillWidth().Gap(space12).Children(func() {
			ui.Text(c, "工作台").FontSize(c.Theme().Metrics.ScaledText(font22)).Bold()
			ui.Row(c).FillWidth().Grow(1).Gap(space4).Items(ui.Center).Children(func() {
				box := ui.TextField(c.Key("catalog-search"), &m.workbenchQuery, "全局搜索", "搜索软件或模块（Ctrl+K）").Grow(1)
				if m.focusWorkbenchSearch {
					box.RequestFocus()
					m.focusWorkbenchSearch = false
				}
				if m.workbenchQuery != "" && button(c.Key("clear-search"), "清空搜索", buttonToolbar).Ghost().Clicked() {
					m.workbenchQuery = ""
				}
			})
		})
		ui.Flow(c.Key("workbench-tabs")).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			for i, label := range [...]string{"模块目录", "软件管理"} {
				catalog := i == 0
				b := button(c.Key(label), label, buttonToolbar)
				if catalog {
					// 目录条目总数缀在页签后；钮的无障碍名仍是"模块目录"，计数只作可见文案，
					// 屏读与按名命中不受数据变化影响。
					b = b.Children(func() {
						ui.Text(c, fmt.Sprintf("%s (%d)", label, m.moduleTotal()))
					})
				}
				if m.moduleCatalogSelected != catalog {
					b = b.Ghost()
				}
				if b.Clicked() {
					m.moduleCatalogSelected = catalog
					m.workbenchQuery = ""
				}
			}
		})
		if m.OnUpgradeHosted != nil && m.batchPanel == "upgrade" {
			m.batchSection(c, "一键升级", "确认执行升级", false, &m.upgradeFlow,
				func() { m.startBatchPreview(&m.upgradeFlow, true) },
				func() { m.runBatchConfirmed(&m.upgradeFlow, true) })
		}
		if m.OnPruneHosted != nil && m.batchPanel == "prune" {
			m.batchSection(c, "清理旧版", "确认删除旧版", true, &m.pruneFlow,
				func() { m.startBatchPreview(&m.pruneFlow, false) },
				func() { m.runBatchConfirmed(&m.pruneFlow, false) })
		}
		if m.updateChecks != nil && len(m.updateChecks) == 0 {
			ui.Wrap(c, "没有已托管的软件可检测更新。")
		}
		query := strings.ToLower(strings.TrimSpace(m.workbenchQuery))
		// 读账失败跨页签可见：错误不许被"模块目录"挡住（纪律 3）。
		if m.err != "" {
			ui.Wrap(c, "无法读取安装记录："+m.err).Color(c.Theme().Danger)
		}
		if query == "" && m.moduleCatalogSelected {
			m.moduleCatalog(c, open)
			return
		}
		wide := c.Bounds().Width >= 860
		ui.Row(c.Key("workspace-grid")).Fill().Gap(space12).Children(func() {
			ui.Column(c.Key("software-panel")).Grow(1).FillHeight().Pad(space12).Gap(space8).Radius(radius12).Background(c.Theme().Card).Border(1, c.Theme().Border).Children(func() {
				if m.err != "" {
					if query != "" {
						m.toolShortcuts(c, query, open)
					}
					return
				}
				filter := m.selectedWorkbenchFilter()
				if query == "" {
					ui.Row(c.Key("catalog-filters")).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
						ui.Flow(c.Key("filter-chips")).Gap(space4).Items(ui.Center).Children(func() {
							// 家底数字直接缀在各筛选钮后（钮即计数）；页签行不再挂摘要小字。
							for _, label := range [...]string{"已托管", "运行中", "全部"} {
								b := button(c.Key(label), fmt.Sprintf("%s (%d)", label, m.filterCount(label)), buttonToolbar)
								if label == filter {
									b = b.Outline()
								} else {
									b = b.Ghost()
								}
								if b.Clicked() {
									m.workbenchFilter, filter = label, label
								}
							}
						})
						ui.Spacer(c).Grow(1)
						m.batchTools(c)
					})
				}
				ui.Divider(c)
				ui.Scroll(c.Key("catalog-list")).Fill().ScrollbarLabels("滚动软件目录", "").Children(func() {
					ui.Column(c).FillWidth().Gap(space4).Children(func() {
						hits := 0
						if query == "" && c.Bounds().Width >= 700 {
							catalogHeader(c)
						}
						for i, row := range m.rows {
							id := m.rowIDs[i]
							if query == "" && !matchesWorkbenchFilter(filter, row, m.presence[id]) {
								continue
							}
							s, ok := spec.Get(id)
							description := ""
							if query != "" {
								description = "本机有安装记录，但此软件未登记。"
								if ok {
									description = categoryTitle(s.Category) + " · " + s.Description
								}
							}
							presence := m.presenceLabel(id, ok)
							if query != "" && !catalogMatches(query, id, row[0], s.Category, description, row[1], row[4], presence) && !catalogMatches(query, s.Aliases...) {
								continue
							}
							hits++
							note := row[4]
							if note == "—" || note == "尚未安装" {
								note = ""
							}
							if result, ok := m.updateChecks[id]; ok && row[1] != "未托管" && m.own.Entries[id].ActiveVersion == result.version {
								version := result.version
								if version == "" {
									version = "未设生效版本"
								}
								if note != "" {
									note += "\n"
								}
								note += "更新检测（" + version + "）：" + result.message
							}
							if hits > 1 {
								ui.Divider(c)
							}
							if catalogRow(c.Key("software:"+id), id, row[0], description, row[2], row[1], presence, note, query != "", c.Bounds().Width < 700) {
								open(id)
							}
						}
						if query != "" && m.toolShortcuts(c, query, open) {
							hits++
						}
						if hits == 0 {
							if query == "" {
								ui.Wrap(c, "当前筛选没有软件。")
							} else {
								ui.Wrap(c, fmt.Sprintf("没有匹配「%s」的软件或模块，请试试其他名称、用途或状态。", strings.TrimSpace(m.workbenchQuery)))
							}
						}
						if !wide && !m.moduleCatalogSelected && len(m.recentApplicationIDs) > 0 {
							m.recentApplications(c, open)
						}
						if !wide && query == "" {
							m.workbenchDetails(c, open)
						}
					})
				})
			})
			if wide && !m.moduleCatalogSelected && m.err == "" {
				ui.Scroll(c.Key("shortcut-panel")).Width(224).FillHeight().ScrollbarLabels("滚动工作台概览", "").Children(func() {
					ui.Column(c).FillWidth().Gap(space12).Children(func() {
						m.workbenchDetails(c, open)
						m.recentApplications(c, open)
					})
				})
			}
		})
	})
}

// 管理列表列宽（列头与数据行共用，保证对齐）。
const (
	wcolVersion = 96
	wcolStatus  = 92
	wcolRunning = 104
	wcolAction  = 56
)

// catalogHeader 是宽屏管理列表的列头，取代每行重复的「生效版本」标签。
func catalogHeader(c ui.C) {
	ui.Row(c.Key("catalog-header")).FillWidth().Gap(space12).PadX(space8).PadY(space4).Items(ui.Center).Children(func() {
		ui.Row(c).Width(listLogoSize).Shrink(0)
		ui.Text(c, "软件").Grow(1).Muted().FontSize(c.Theme().Metrics.ScaledText(font11))
		ui.Text(c, "生效版本").Width(wcolVersion).Shrink(0).Muted().FontSize(c.Theme().Metrics.ScaledText(font11))
		ui.Text(c, "状态").Width(wcolStatus).Shrink(0).Muted().FontSize(c.Theme().Metrics.ScaledText(font11))
		ui.Text(c, "运行").Width(wcolRunning).Shrink(0).Muted().FontSize(c.Theme().Metrics.ScaledText(font11))
		ui.Text(c, "操作").Width(wcolAction).Shrink(0).Muted().FontSize(c.Theme().Metrics.ScaledText(font11))
	})
	ui.Divider(c)
}

func catalogRow(c ui.C, id, name, description, version, status, presence, note string, showFullDescription, compact bool) bool {
	row := ui.Row(c).FillWidth().PadX(space8).PadY(space8).Gap(space12).Items(ui.Center).Radius(radius6)
	row = navInteraction(row, tokensFor(*c.Theme()), false)
	row.HitWith(ui.ID(c), "打开"+name, gfx.HitOptions{Role: gfx.RoleButton})
	row.Children(func() {
		ListLogo(c, id)
		ui.Column(c).Basis(0).Grow(1).Gap(space4).Children(func() {
			ui.Text(c, name).FillWidth().Bold().Ellipsis()
			if showFullDescription {
				ui.Wrap(c, description).FillWidth().Muted()
			}
			if compact {
				ui.Text(c, "生效版本："+version).FillWidth().Ellipsis().Muted()
			}
			if note != "" {
				ui.Wrap(c, note)
			}
		})
		if !compact {
			ui.Text(c, version).Width(wcolVersion).Shrink(0).Ellipsis()
			ui.Row(c).Width(wcolStatus).Shrink(0).Items(ui.Center).Children(func() {
				if status != "" {
					badge(c, status, statusTone(status))
				}
			})
			ui.Row(c).Width(wcolRunning).Shrink(0).Items(ui.Center).Children(func() {
				presenceChip(c, presence)
			})
			ui.Text(c, "管理 ›").Width(wcolAction).Shrink(0).Muted()
		} else {
			ui.Column(c).Shrink(0).Gap(space4).Children(func() {
				if status != "" {
					badge(c, status, statusTone(status))
				}
				if isRunning(presence) {
					presenceChip(c, presence)
				}
			})
		}
	})
	return row.Clicked()
}

// toolIntroductions 是自研功能页的一句话简介（口径同各页页头 Summary）：
// 这些页不在 spec 名录里，模块目录与快捷条用这份内置说明补悬浮简介。
var toolIntroductions = map[string]string{
	spec.FeatureQuickwheel: "长按右键呼出快捷轮盘，松手后保留；悬停分组展开成员，左键执行。",
	spec.FeatureNettest:    "对目标做一次 TCP 连通或代理出口验证：只探测可达性，不改动本机与目标的任何配置。",
	spec.FeatureLan:        "查看当前网络中有响应的设备，按 IP 或 MAC 识别并添加备注。",
	spec.FeaturePublicIP:   "查看公网地址和网卡配置，或诊断到指定目标的网络路径。",
	spec.FeatureWiFi:       "列出本机已保存的 Wi-Fi 网络与密码；离开页面即丢弃含密码的缓存。",
	spec.FeaturePortKill:   "先查询本机端口占用；只有可操作的进程才能在二次确认后结束。",
	spec.FeaturePortscan:   "对单个目标的多个端口发起 TCP 连接探测，实时列出有响应的端口；属主动出网动作。",
	spec.FeatureSysInfo:    "本机软硬件档案：只读采集，不修改系统或进程。",
	spec.FeatureEnvCheck:   "检测本机开发工具链的安装路径与版本；不安装、不升级任何工具。",
	spec.FeatureAICLI:      "管理 Claude Code、Codex 和 Oh My Pi 的安装与数据目录。",
	spec.FeatureTerminal:   "在归墟内打开 Windows 终端或 AI 命令行独立版。",
	spec.FeatureJSON:       "把 JSON 格式化、压缩或校验：纯本地处理，不联网、不改动任何文件。",
	spec.FeatureQRCode:     "把文本、网址或其它内容生成二维码：纯本地图像，不联网、不保存内容。",
	spec.FeatureWSL:        "管理本机 Linux 发行版、资源配置与设备连接。",
}

// toolIntroduction 返回自研功能页的内置简介；没有登记则返回空串。
func toolIntroduction(id string) string { return toolIntroductions[id] }

// toolShortcuts keeps built-in pages one click away without presenting them as installed software.
func (m *Model) toolShortcuts(c ui.C, query string, open func(string)) bool {
	found := false
	for _, item := range m.externalPages {
		if catalogMatches(query, item.ID, item.Label, item.Category, categoryTitle(item.Category)) {
			found = true
			break
		}
	}
	if found {
		ui.Text(c, "快捷工具").Bold()
		ui.Flow(c.Key("tool-shortcuts")).FillWidth().Gap(space4).Children(func() {
			for _, item := range m.externalPages {
				if !catalogMatches(query, item.ID, item.Label, item.Category, categoryTitle(item.Category)) {
					continue
				}
				chip := button(c.Key("manager:"+item.ID), item.Label, buttonToolbar).Outline()
				if intro := toolIntroduction(item.ID); intro != "" {
					chip = chip.Tooltip(intro)
				}
				if chip.Clicked() {
					open(item.ID)
				}
			}
		})
	}
	return found
}

func (m *Model) workbenchDetails(c ui.C, open func(string)) {
	tk := tokensFor(*c.Theme())
	panelCard(c.Key("running")).Children(func() {
		ui.Text(c, "正在运行").Bold()
		count := 0
		for i, id := range m.rowIDs {
			state := m.presence[id]
			if !isRunning(state) {
				continue
			}
			count++
			row := c.Key("running:" + id)
			box := navInteraction(ui.Row(row).FillWidth().Gap(space8).Items(ui.Center).Radius(radius6), tk, false)
			box.HitWith(ui.ID(row), m.rows[i][0], gfx.HitOptions{Role: gfx.RoleButton})
			box.Children(func() {
				ListLogo(row, id)
				ui.Text(row, m.rows[i][0]).Grow(1).Ellipsis().Bold()
				presenceChip(row, state)
			})
			if box.Clicked() {
				open(id)
			}
		}
		if count == 0 {
			ui.Wrap(c, "暂无已确认运行的软件").Muted()
		}
	})
}

func (m *Model) recentApplications(c ui.C, open func(string)) {
	panelCard(c.Key("recents")).Children(func() {
		ui.Text(c, "最近使用").Bold()
		if len(m.recentApplicationIDs) == 0 {
			ui.Wrap(c, "从工作台打开软件后，入口会显示在这里。").Muted()
			return
		}
		ui.Flow(c).Gap(space4).Children(func() {
			for i := len(m.recentApplicationIDs) - 1; i >= 0; i-- {
				id := m.recentApplicationIDs[i]
				title := id
				if s, ok := spec.Get(id); ok {
					title = s.NameCN
				} else {
					for _, item := range m.externalPages {
						if item.ID == id {
							title = item.Label
							break
						}
					}
				}
				if button(c.Key(id), title, buttonToolbar).Outline().Clicked() {
					open(id)
					break
				}
			}
		})
	})
}

func catalogMatches(query string, fields ...string) bool {
	for _, field := range fields {
		if strings.Contains(strings.ToLower(field), query) {
			return true
		}
	}
	return false
}
