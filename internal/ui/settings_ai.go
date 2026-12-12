package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/vivaui/viva/app"
	ui "github.com/vivaui/viva/ui"

	"guixu/internal/mcp"
	"guixu/internal/mcpwizard"
	"guixu/internal/spec"
)

// aiAccessSection 是"设置 → AI 接入"（口径对齐 hanxi）：
// 客户端一键接入是主角；手动片段收进折叠区兜底；工具面与 portkill 闸
// 如实呈现——面板只读授权状态，开闸必须机主手改文件（两把钥匙不同源）。
func (p *SettingsPanel) aiAccessSection(c ui.C) {
	if p.aiTab == "" {
		p.aiTab = "MCP"
	}
	// 分区页签：不止 MCP——技能目录（skills）也归这里管。
	ui.Flow(c.Key("ai-tabs")).FillWidth().Gap(space4).Children(func() {
		for _, tab := range [...]string{"MCP", "Skills"} {
			b := button(c.Key("ai-tab-"+tab), map[bool]string{true: "MCP 接入", false: "Skills 管理"}[tab == "MCP"], buttonToolbar)
			if p.aiTab != tab {
				b.Outline()
			}
			if b.Clicked() {
				p.aiTab, p.aiNote = tab, ""
				p.aiRefresh()
			}
		}
	})
	if p.aiTab == "Skills" {
		p.aiSkillsTab(c)
		return
	}
	p.aiMcpTab(c)
}

func (p *SettingsPanel) aiMcpTab(c ui.C) {
	p.aiRefresh()
	exe := p.exePath
	if exe == "" {
		exe = "guixu.exe"
	}
	snippet := "{\n  \"mcpServers\": {\n    \"guixu\": {\n      \"command\": \"" +
		strings.ReplaceAll(exe, "\\", "/") + "\",\n      \"args\": [\"mcp\"]\n    }\n  }\n}"

	ui.Wrap(c, "把归墟的无头 MCP 服务（guixu.exe mcp）接进 AI 客户端：已建档的客户端直接点「接入」，"+
		"写它自己的配置、自动留备份；没建档的展开下方片段手动贴。").FillWidth()

	// ── 客户端：一行一档，状态与动作都在行尾 ──────────────────────
	for _, st := range p.aiClients {
		ui.Row(c.Key("ai-row-" + st.ID)).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			switch {
			case !st.Found:
				Badge(c, "未检测到", BadgeNeutral)
			case st.Attached:
				Badge(c, "已接入", BadgeAccent)
			default:
				Badge(c, "可接入", BadgeWarning)
			}
			ui.Text(c, st.Name).Width(104)
			ui.Text(c, st.Path).Muted().Grow(1).Ellipsis()
			if st.Found {
				if !st.Attached {
					if button(c.Key("ai-attach-"+st.ID), "接入", buttonInline).Outline().Clicked() {
						p.aiAct(st, "接入")
					}
				} else {
					if button(c.Key("ai-re-attach-"+st.ID), "重新接入", buttonInline).Outline().Clicked() {
						p.aiAct(st, "接入")
					}
					if button(c.Key("ai-detach-"+st.ID), "取消接入", buttonInline).DestructiveOutline().Clicked() {
						p.aiAct(st, "取消")
					}
				}
			}
		})
	}
	if p.aiNote != "" {
		ui.Wrap(c, p.aiNote).Muted()
	}

	// ── 手动接入片段：默认折叠，兜底才展开 ────────────────────────
	ui.Divider(c)
	toggleLabel := map[bool]string{true: "▾ 收起", false: "▸ 展开"}[p.aiSnippetOpen]
	if button(c.Key("ai-snippet-toggle"), "手动接入片段 "+toggleLabel, buttonInline).Outline().Clicked() {
		p.aiSnippetOpen = !p.aiSnippetOpen
		p.aiNote = ""
	}
	if p.aiSnippetOpen {
		ui.Wrap(c, "贴进任何支持 stdio MCP 的客户端（Cline、Cursor 的其它档等），客户端会自己拉起服务。").Muted()
		ui.Column(c).FillWidth().Pad(space8).Radius(radius8).Background(c.Theme().Muted).Children(func() {
			for _, line := range strings.Split(snippet, "\n") {
				ui.Text(c, line).FontSize(c.Theme().Metrics.ScaledText(font12))
			}
		})
		if button(c.Key("ai-copy"), "复制接入配置", buttonInline).Outline().Clicked() {
			if err := app.SetClipboardText(snippet); err != nil {
				p.aiNote = "复制失败：" + err.Error()
			} else {
				p.aiNote = "接入配置已复制（含本机 exe 绝对路径）"
			}
		}
	}

	// ── 工具面与授权：常态只留一行摘要，展开看台账 ────────────────
	ui.Divider(c)
	if button(c.Key("ai-surface-toggle"), "工具面与授权 "+toggleLabel2(p.aiSurfaceOpen), buttonInline).Outline().Clicked() {
		p.aiSurfaceOpen = !p.aiSurfaceOpen
	}
	if p.aiSurfaceOpen {
		for _, t := range mcp.Surface() {
			ui.Row(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
				tone := BadgeAccent
				switch t.Risk {
				case "出网":
					tone = BadgeWarning
				case "破坏性":
					tone = BadgeDanger
				}
				Badge(c, t.Risk, tone)
				ui.Text(c, t.Name).Grow(1).Ellipsis()
				ui.Text(c, t.Desc).Muted().Width(300).Ellipsis()
			})
		}
	}
	// portkill 闸状态是安全事实，不折叠、常驻一行。
	accessPath := filepath.Join(p.Root(), "state", "mcp-access.json")
	ui.Row(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
		switch {
		case p.aiAccessErr != "":
			Badge(c, "闸异常", BadgeDanger)
		case p.aiPortkill:
			Badge(c, "portkill 已放行", BadgeWarning)
		default:
			Badge(c, "portkill 默认关", BadgeNeutral)
		}
		switch {
		case p.aiAccessErr != "":
			ui.Wrap(c, "授权文件读不动："+p.aiAccessErr).Grow(1).Color(c.Theme().Danger)
		case p.aiPortkill:
			ui.Wrap(c, "查杀两件已进 tools/list；执行仍需一次性 token + 三指纹复核，系统关键进程与归墟自身永久拒杀。").Grow(1).Muted()
		default:
			ui.Wrap(c, "查杀两件在 tools/list 里根本不出现，客户端看不见也调不动。").Grow(1).Muted()
		}
		if p.OnOpenDataDir != nil && button(c.Key("ai-open"), "打开闸文件", buttonInline).Outline().Clicked() {
			if err := p.OnOpenDataDir(filepath.Dir(accessPath)); err != nil {
				p.aiNote = "打开目录失败：" + err.Error()
			} else {
				p.aiNote = "已打开 state 目录（闸文件 " + filepath.Base(accessPath) + "，写 {\"portkill\": true} 放行）"
				p.aiRefresh()
			}
		}
	})
	ui.Wrap(c, "开/关闸只认手改这个文件——面板刻意不做开关：界面一键放行等于没有闸。").Muted()
	ui.Text(c, accessPath).Muted().FontSize(c.Theme().Metrics.ScaledText(font12)).FillWidth().Ellipsis()
}

// aiSkillsTab 管各客户端的本地技能目录：扫描现状、一键装/卸"归墟使用
// 技能"（教客户端 agent 调 guixu 工具面的 SKILL.md）、开目录看明细。
func (p *SettingsPanel) aiSkillsTab(c ui.C) {
	ui.Wrap(c, "扫描已建档客户端的技能目录（SKILL.md 约定）。可一键把「归墟使用技能」装进客户端——"+
		"装进去的是教它的 agent 怎么调 guixu 工具面的说明书，卸载只认归墟自己生成的档。").FillWidth()
	for _, r := range p.aiSkillRoots {
		ours := false
		for _, sk := range r.Skills {
			if sk.Ours {
				ours = true
			}
		}
		ui.Row(c.Key("ai-skill-" + r.ClientID)).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			switch {
			case !r.Exists && !parentExistsUI(r.Path):
				Badge(c, "未检测到", BadgeNeutral)
			case ours:
				Badge(c, "已装归墟", BadgeAccent)
			case len(r.Skills) > 0:
				Badge(c, fmt.Sprintf("%d 枚技能", len(r.Skills)), BadgeWarning)
			default:
				Badge(c, "空目录", BadgeNeutral)
			}
			ui.Text(c, r.ClientName).Width(104)
			ui.Text(c, r.Path).Muted().Grow(1).Ellipsis()
			if r.Derived {
				ui.Text(c, "推导位").Muted().FontSize(c.Theme().Metrics.ScaledText(font11))
			}
			if r.Exists || parentExistsUI(r.Path) {
				ob := button(c.Key("ai-skill-install-"+r.ClientID), map[bool]string{true: "更新归墟技能", false: "安装归墟技能"}[ours], buttonInline).Outline()
				if ob.Clicked() {
					note, err := mcpwizard.InstallSkill(r.ClientID)
					p.aiSkillNote(c, r.ClientName, note, err)
				}
				if ours {
					if button(c.Key("ai-skill-uninstall-"+r.ClientID), "卸载", buttonInline).DestructiveOutline().Clicked() {
						note, err := mcpwizard.UninstallSkill(r.ClientID)
						p.aiSkillNote(c, r.ClientName, note, err)
					}
				}
				if p.OnOpenDataDir != nil && r.Exists && button(c.Key("ai-skill-open-"+r.ClientID), "打开", buttonInline).Outline().Clicked() {
					if err := p.OnOpenDataDir(r.Path); err != nil {
						p.aiNote = "打开目录失败：" + err.Error()
					}
				}
			}
		})
		// 明细：扫到的技能名一行灰字点出（含无效档如实标"缺 SKILL.md"）。
		if r.Exists && len(r.Skills) > 0 {
			names := make([]string, 0, len(r.Skills))
			for i, sk := range r.Skills {
				if i >= 6 {
					names = append(names, fmt.Sprintf("…共 %d 枚", len(r.Skills)))
					break
				}
				if !sk.Valid {
					names = append(names, sk.Name+"（缺 SKILL.md）")
					continue
				}
				names = append(names, sk.Name)
			}
			ui.Text(c, strings.Join(names, " · ")).Muted().FontSize(c.Theme().Metrics.ScaledText(font12)).FillWidth().Ellipsis()
		}
	}
	if p.aiNote != "" {
		ui.Wrap(c, p.aiNote).Muted()
	}
}

func (p *SettingsPanel) aiSkillNote(c ui.C, name, note string, err error) {
	if err != nil {
		p.aiNote = name + "：" + err.Error()
	} else {
		p.aiNote = name + "：" + note
	}
	p.aiRefresh()
}

func parentExistsUI(path string) bool {
	fi, err := os.Stat(filepath.Dir(path))
	return err == nil && fi.IsDir()
}

func toggleLabel2(open bool) string {
	return map[bool]string{true: "▾ 收起", false: "▸ 展开"}[open]
}

// aiAct 执行接入/取消并把结果话术留在屏上，随后重扫现场。
func (p *SettingsPanel) aiAct(st mcpwizard.Status, kind string) {
	var (
		note string
		err  error
	)
	if kind == "接入" {
		note, err = mcpwizard.Attach(st.ID, p.exePath)
	} else {
		note, err = mcpwizard.Detach(st.ID, p.exePath)
	}
	if err != nil {
		p.aiNote = st.Name + "：" + err.Error()
	} else {
		p.aiNote = st.Name + "：" + note
	}
	p.aiRefresh()
}

// aiRefresh 重读自身路径、客户端现场与授权文件（进分区/动作后各扫一次）。
func (p *SettingsPanel) aiRefresh() {
	if p.exePath == "" {
		if ex, err := os.Executable(); err == nil {
			p.exePath = ex
		}
	}
	p.aiClients = mcpwizard.Detect(p.exePath)
	p.aiSkillRoots = mcpwizard.ScanSkills()
	p.aiPortkill, p.aiAccessErr = false, ""
	data, err := os.ReadFile(filepath.Join(p.Root(), "state", "mcp-access.json"))
	if err != nil {
		if !os.IsNotExist(err) {
			p.aiAccessErr = err.Error()
		}
		return
	}
	var doc map[string]bool
	if err := json.Unmarshal(data, &doc); err != nil {
		p.aiAccessErr = err.Error()
		return
	}
	// 键名走 spec 单源（判据：功能名只许 spec 一处硬编码）。
	p.aiPortkill = doc[spec.FeaturePortKill]
}
