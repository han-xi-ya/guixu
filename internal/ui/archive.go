package ui

import (
	"strconv"

	"github.com/vivaui/viva/ui"
)

// ArchiveRelease 是一个可归档的上游发布包，摘要/体量已由后端算好（红线：界面不自己算数）。
type ArchiveRelease struct {
	Version, DigestText, SizeText string
}

// ArchiveActions 注入归档所需的引擎侧操作。internal/ui 不 import engine（依赖方向判据），
// 装配层提供这些回调；取数/下载/校验在别处线程跑，done 在 UI 线程回调（app.Invalidator）。
type ArchiveActions struct {
	Name    string // 显示名（归档源不在 spec.Get 注册表里，随 actions 传入）
	Summary string // 页头说明
	Repo    string // owner/name，仅展示
	Load    func(done func(local []string, err error))
	Remote  func(done func(rows []ArchiveRelease, cached bool, err error))
	Archive func(version string, transfer *DownloadProgress, done func(err error))
	Verify  func(version string, done func(err error))
	Remove  func(version string, done func(err error))
}

type archivePanel struct {
	a        ArchiveActions
	local    []string
	remote   []ArchiveRelease
	message  string
	confirm  string
	busy     bool
	loaded   bool
	transfer *DownloadProgress
}

// SetArchivePanel registers an archive-only management page for id (opaque release files,
// never launch targets). It renders with the same components as the hosted console.
func (m *Model) SetArchivePanel(id string, a ArchiveActions) {
	if m.archives == nil {
		m.archives = map[string]*archivePanel{}
	}
	m.archives[id] = &archivePanel{a: a}
}

func (p *archivePanel) loadLocal() {
	p.busy = true
	p.a.Load(func(local []string, err error) {
		p.busy = false
		p.loaded = true
		p.local = local
		if err != nil {
			p.message = "读取本地归档失败：" + err.Error()
		}
	})
}

// Archive 画归档页：页头（图标 + 名称 + 边界声明）→ 本地归档 → 官方发布包。
func (m *Model) Archive(c ui.C, id string) {
	p := m.archives[id]
	if p == nil {
		ui.Text(c, "此软件没有归档入口").Muted()
		return
	}
	if !p.loaded && !p.busy {
		p.loadLocal()
	}
	// 页头/滚动区走全站单源外壳；归档页是单页（无控制台/版本之分），
	// 不传 Tabs 就不画右上角标签（缺席按能力整件不画）。
	shell := PageShell{
		ID:      id,
		Title:   p.a.Name,
		Summary: p.a.Summary,
		Scroll:  func(string) string { return "滚动归档详情" },
	}
	shell.View(c, func(string) {
		if p.transfer != nil {
			p.transfer.View(c)
		}
		if p.message != "" {
			ui.Wrap(c, p.message)
		}
		p.localSection(c, id)
		p.remoteSection(c, id)
	})
}

func (p *archivePanel) localSection(c ui.C, id string) {
	panelCard(c.Key("local-archive")).Children(func() {
		ui.Row(c).FillWidth().Items(ui.Center).Gap(space8).Children(func() {
			ui.Text(c, "本地归档").FontSize(c.Theme().Metrics.ScaledText(font16)).Bold().Grow(1)
			if p.loaded && !p.busy {
				badge(c, strconv.Itoa(len(p.local))+" 个版本", badgeNeutral)
			}
			if button(c, "刷新", buttonInline).Ghost().Disabled(p.busy).Clicked() {
				p.loadLocal()
			}
		})
		if p.loaded && len(p.local) == 0 && !p.busy {
			ui.Wrap(c, "无本地归档，去下方官方发布包校验并归档。").Muted()
		}
		for _, v := range p.local {
			row := c.Key("local:" + v)
			ui.Divider(row)
			ui.Row(row).FillWidth().Items(ui.Center).Gap(space8).Children(func() {
				ui.Text(row, v).Bold().Grow(1)
				if p.confirm == v {
					if button(row.Key("confirm"), "确认删除", buttonInline).DestructiveOutline().Disabled(p.busy).Clicked() {
						p.busy = true
						p.a.Remove(v, func(err error) {
							p.busy = false
							p.confirm = ""
							if err != nil {
								p.message = "删除失败：" + err.Error()
							} else {
								p.message = "已删除 " + v
							}
							p.loadLocal()
						})
					}
					if button(row.Key("cancel"), "取消", buttonInline).Outline().Clicked() {
						p.confirm = ""
					}
					return
				}
				if button(row.Key("verify"), "校验", buttonInline).Outline().Disabled(p.busy).Clicked() {
					p.busy = true
					p.a.Verify(v, func(err error) {
						p.busy = false
						if err != nil {
							p.message = v + " 校验失败：" + err.Error()
						} else {
							p.message = v + " 与获取时的官方 SHA-256 一致"
						}
					})
				}
				if button(row.Key("remove"), "删除", buttonInline).Ghost().Disabled(p.busy).Clicked() {
					p.confirm = v
				}
			})
		}
	})
}

func (p *archivePanel) remoteSection(c ui.C, id string) {
	panelCard(c.Key("remote-archive")).Children(func() {
		ui.Row(c).FillWidth().Items(ui.Center).Gap(space8).Children(func() {
			ui.Text(c, "官方发布包").FontSize(c.Theme().Metrics.ScaledText(font16)).Bold().Grow(1)
			if button(c, "查询可校验版本", buttonInline).Outline().Disabled(p.busy).Clicked() {
				p.busy = true
				p.a.Remote(func(rows []ArchiveRelease, cached bool, err error) {
					p.busy = false
					p.remote = rows
					if err != nil {
						p.message = "查询发布失败：" + err.Error()
					} else {
						p.message = "可获取 " + strconv.Itoa(len(rows)) + " 个版本"
						if cached {
							p.message += "（上游不可达，使用旧缓存）"
						}
					}
				})
			}
		})
		ui.Wrap(c, p.a.Repo+" · 仅列出提供官方 SHA-256 的发布包；归档只保存原包并校验，不解压、不运行。").Muted()
		if len(p.remote) == 0 && !p.busy {
			ui.Wrap(c, "点「查询可校验版本」列出上游发布包。").Muted()
		}
		for _, r := range p.remote {
			row := c.Key("remote:" + r.Version)
			ui.Divider(row)
			ui.Row(row).FillWidth().Items(ui.Center).Gap(space8).Children(func() {
				ui.Column(row).Basis(0).Grow(1).Gap(2).Children(func() {
					ui.Text(row, r.Version).Bold()
					ui.Row(row).Gap(space8).Children(func() {
						if r.DigestText != "" {
							ui.Text(row, r.DigestText).Muted()
						}
						if r.SizeText != "" {
							ui.Text(row, r.SizeText).Muted()
						}
					})
				})
				if button(row.Key("get"), "校验并归档", buttonInline).Outline().Disabled(p.busy).Clicked() {
					p.busy = true
					p.transfer = new(DownloadProgress)
					p.a.Archive(r.Version, p.transfer, func(err error) {
						p.busy = false
						p.transfer = nil
						if err != nil {
							p.message = "归档失败：" + err.Error()
						} else {
							p.message = "已验证并归档 " + r.Version
						}
						p.loadLocal()
					})
				}
			})
		}
	})
}
