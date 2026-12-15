package ui

import (
	"strconv"
	"strings"

	"github.com/vivaui/viva/ui"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

type LocalVersionRow struct {
	Version, Directory, Problem string
	Selected                    bool
}

type HostedVersionPanel struct {
	Load func(string) ([]LocalVersionRow, error)
	// Select 切生效版；done 的第二参数是接线侧的附加话术（如 MCP 登记跟版），可空。
	Select         func(string, string, func(error, string))
	OpenDirectory  func(string, string) error
	OpenRepository func(string) error

	book          *ledger.OwnLedger
	id, message   string
	feedbackEpoch uint64
	expanded      string
	rows          []LocalVersionRow
	loadErr       error
}

// Supersede feedback from an earlier action, including a selection still in flight.
func (p *HostedVersionPanel) clearFeedback() {
	p.feedbackEpoch++
	p.message = ""
}

func (p *HostedVersionPanel) View(c ui.C, id string, m *Model) {
	if p.id != id {
		p.clearFeedback()
		p.expanded = ""
	}
	if p.id != id || p.book != m.own {
		p.id, p.book = id, m.own
		p.rows, p.loadErr = p.Load(id)
	}
	_, registered := spec.Get(id)
	showImport := registered && m.importEntry != nil
	ui.Flow(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
		ui.Text(c, "本地安装版本").FontSize(c.Theme().Metrics.ScaledText(font16)).Bold()
		if p.loadErr == nil {
			ui.Badge(c, strconv.Itoa(len(p.rows))+" 个版本").Secondary()
		}
		if button(c, "刷新本地版本", buttonInline).Clicked() {
			m.reloadLedger()
			p.id = ""
		}
		if showImport {
			m.importEntry(c.Key("import-entry"), id)
		}
		if p.OpenRepository != nil && button(c, "打开官方仓库", buttonInline).Clicked() {
			p.clearFeedback()
			if err := p.OpenRepository(id); err != nil {
				p.message = "打开官方仓库失败：" + err.Error()
			}
		}
	})
	if showImport {
		m.importPanel(c.Key("import"), id)
	}
	if p.message != "" {
		ui.Wrap(c, p.message)
	}
	if p.loadErr != nil {
		ui.Wrap(c, "读取本地版本失败："+p.loadErr.Error()).Color(c.Theme().Danger)
	} else if len(p.rows) == 0 {
		panelCard(c).Children(func() {
			ui.Wrap(c, "暂无已安装版本。").Muted()
		})
	}
	if p.loadErr == nil && len(p.rows) != 0 {
		ui.Flow(c.Key("local-version-cards")).FillWidth().Gap(space8).Children(func() {
			for _, r := range p.rows {
				p.versionCard(c.Key(id).Key(r.Version), id, m, r)
			}
		})
		if p.expanded != "" {
			for _, r := range p.rows {
				if r.Version == p.expanded {
					p.versionDetails(c.Key(id).Key(r.Version).Key("expanded"), id, m, r)
					break
				}
			}
		}
	}
}

// localInstallSize 从本机远端快照里取后端**已经算好**的这一版体量（与版本表大小列
// 同一个 `engine.installSize` 口径，界面不摸盘、不换算）。
// 空串 = 快照还没到、或这一版没落位 ⇒ 整件不画，不写"未知"糊过去。
func (m *Model) localInstallSize(id, version string) string {
	if state := m.remote[id]; state != nil {
		for _, r := range state.Rows {
			if r.Version == version {
				return r.InstallSizeText
			}
		}
	}
	return ""
}

// hostedPortable 报告这一家是不是便携形态：托管安装闸（`engine.hostedFormOK`）只认
// zip / bareExe 解包即跑，nsis 安装器与 MSIX 包渠道不是便携。
// 判定只读 spec 声明字段，界面不维护具体软件名单。
func hostedPortable(id string) bool {
	s, ok := spec.Get(id)
	if !ok || s.Quirks.MSIX {
		return false
	}
	switch strings.ToLower(s.Asset.Kind) {
	case "", "zip", "bareExe":
		return true
	}
	return false
}

func (p *HostedVersionPanel) versionCard(c ui.C, id string, m *Model, r LocalVersionRow) {
	card := panelCard(c).Width(244)
	if r.Selected {
		card = card.Border(2, c.Theme().Primary)
	}
	size := m.localInstallSize(id, r.Version)
	portable := hostedPortable(id)
	card.Children(func() {
		ui.Wrap(c, r.Version).FontSize(c.Theme().Metrics.ScaledText(font16)).Bold()
		// 弱化信息区：状态/形态 chip 与体量同排（chip 走 §4.1 单源 badge，
		// 字号用梯子常量），放不下自动换行，不抢版本名的视觉重心。
		ui.Flow(c).Gap(space4).Items(ui.Center).Children(func() {
			if r.Selected {
				badge(c, "当前", badgeAccent)
			} else if r.Problem == "" {
				badge(c, "本地已安装", badgeNeutral)
			}
			if portable {
				badge(c, "便携", badgeNeutral)
			}
			if size != "" {
				ui.Text(c, size).Muted().FontSize(c.Theme().Metrics.ScaledText(font12))
			}
		})
		if r.Problem != "" {
			ui.Wrap(c, "落位无法验证："+r.Problem).Color(c.Theme().WarningColor())
		}
		ui.Flow(c).Gap(space8).Children(func() {
			if p.Select != nil && !r.Selected && button(c.Key("select"), "设为当前", buttonInline).Disabled(m.versionBusy || r.Problem != "").Clicked() {
				m.versionBusy = true
				p.clearFeedback()
				epoch := p.feedbackEpoch
				if p.expanded != r.Version {
					p.expanded = ""
				}
				p.message = "正在验证 " + r.Version
				p.Select(id, r.Version, func(err error, note string) {
					m.versionBusy = false
					m.RefreshHosted(id)
					if p.feedbackEpoch == epoch && p.id == id {
						if err != nil {
							p.message = "切换失败：" + err.Error()
						} else {
							p.message = "下次启动使用 " + r.Version + "；未更改运行中的进程。"
							if note != "" {
								p.message += "；" + note
							}
						}
					}
				})
			}
			details := "详情"
			if p.expanded == r.Version {
				details = "收起"
			}
			if button(c.Key("details"), details, buttonInline).Ghost().Clicked() {
				p.clearFeedback()
				if p.expanded == r.Version {
					p.expanded = ""
				} else {
					p.expanded = r.Version
				}
			}
		})
	})
}

func (p *HostedVersionPanel) versionDetails(c ui.C, id string, m *Model, r LocalVersionRow) {
	panelCard(c).Children(func() {
		ui.Wrap(c, r.Version+" · 安装详情").Bold()
		if p.OpenDirectory != nil && button(c.Key("open"), "打开安装目录", buttonInline).Disabled(r.Problem != "").Clicked() {
			p.clearFeedback()
			if err := p.OpenDirectory(id, r.Version); err != nil {
				p.message = "打开目录失败：" + err.Error()
			}
		}
		if r.Directory != "" {
			ui.Wrap(c, "安装路径："+r.Directory)
		} else {
			ui.Wrap(c, "安装路径未确认")
		}
		if m.own != nil {
			if e := m.own.Entries[id]; e != nil {
				if _, ok := e.Takeovers[r.Version]; ok {
					ui.Wrap(c, "安装凭据："+receiptText(r.Version, e))
					return
				}
			}
		}
		ui.Wrap(c, "未登记安装凭据")
	})
}
