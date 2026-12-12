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
	"guixu/internal/skilllib"
	"guixu/internal/spec"
)

// aiAccessSection 是"设置 → AI 接入"（口径对齐 hanxi）：
// 客户端一键接入是主角；手动片段收进折叠区兜底；工具面与 portkill 闸
// 如实呈现——面板只读授权状态，开闸必须机主手改文件（两把钥匙不同源）。
func (p *SettingsPanel) aiAccessSection(c ui.C) {
	if !p.aiScanned {
		p.aiRefresh()
		p.aiScanned = true
	}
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
	// ── 工具开关：逐件独立，默认全开（机主裁定）；每次调用现读，即时生效 ──
	if p.aiSurfaceOpen {
		ui.Divider(c)
	}
	ui.Text(c, "工具开关（默认全开 · 关掉后客户端调用会被如实拒绝）").Bold()
	for _, sw := range p.aiSwitches {
		ui.Row(c.Key("ai-sw-" + sw.Key)).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			tone := BadgeAccent
			switch sw.Risk {
			case "出网":
				tone = BadgeWarning
			case "破坏性":
				tone = BadgeDanger
			}
			Badge(c, sw.Risk, tone)
			ui.Text(c, sw.Name).Grow(1)
			cur := sw.Enabled
			label := map[bool]string{true: "开", false: "关"}[cur]
			sb := button(c.Key("ai-sw-toggle-"+sw.Key), label, buttonInline)
			if cur {
				sb.Outline()
			}
			if sb.Clicked() {
				if err := mcp.SetToolSwitch(p.Root(), sw.Key, !cur); err != nil {
					p.aiNote = "写开关失败：" + err.Error()
				} else {
					p.aiNote = sw.Name + "：" + map[bool]string{true: "已开启", false: "已关闭"}[!cur] + "（正在跑的客户端会话下一次调用即生效）"
				}
				p.aiRefresh()
			}
		})
	}
	// portkill 的运行时双保险不随开关消失——关的是入口，不关的是纪律。
	ui.Wrap(c, "portkill 即便开着，杀伤仍需 prepare 一次性令牌（120 秒）+ execute 三指纹复核；"+
		"系统关键进程与归墟自身永久拒杀。授权文件坏掉时只有 portkill 按关处理（fail-closed）。").Muted()
	ui.Row(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
		accessPath := filepath.Join(p.Root(), "state", "mcp-access.json")
		ui.Text(c, accessPath).Muted().Grow(1).Ellipsis()
		if p.OnOpenDataDir != nil && button(c.Key("ai-open"), "打开所在目录", buttonInline).Outline().Clicked() {
			if err := p.OnOpenDataDir(filepath.Dir(accessPath)); err != nil {
				p.aiNote = "打开目录失败：" + err.Error()
			}
		}
	})
	if p.aiNote != "" {
		ui.Wrap(c, p.aiNote).Muted()
	}
}

func (p *SettingsPanel) aiSkillsTab(c ui.C) {
	ui.Wrap(c, "扫描已建档客户端的技能目录（SKILL.md 约定）：看装了什么、点开直接预览正文。"+
		"归墟不自装说明书技能——MCP 接上后工具清单与用法由 tools/list 自带，重复建档只会过时。").FillWidth()
	for _, r := range p.aiSkillRoots {
		ui.Row(c.Key("ai-skill-" + r.ClientID)).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			switch {
			case !r.Exists && !mcpwizard.ParentExists(r.Path):
				Badge(c, "未检测到", BadgeNeutral)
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
			if r.Exists && p.OnOpenDataDir != nil && button(c.Key("ai-skill-open-"+r.ClientID), "打开", buttonInline).Outline().Clicked() {
				if err := p.OnOpenDataDir(r.Path); err != nil {
					p.aiNote = "打开目录失败：" + err.Error()
				}
			}
		})
		// 明细：技能名逐枚成钮，点开就地预览 SKILL.md；无效档如实标缺档。
		if r.Exists && len(r.Skills) > 0 {
			ui.Flow(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				for _, sk := range r.Skills {
					key := r.ClientID + "/" + sk.Name
					label := map[bool]string{true: sk.Name, false: sk.Name + "（缺 SKILL.md）"}[sk.Valid]
					b := button(c.Key("ai-skill-pick-"+key), label, buttonInline)
					if p.aiPreviewKey == key {
						b.Outline()
					}
					if b.Clicked() {
						if p.aiPreviewKey == key {
							p.aiPreviewKey, p.aiPreviewText = "", ""
						} else if sk.Valid {
							p.aiPreviewKey = key
							if text, err := mcpwizard.ReadSkillMD(sk.Path); err == nil {
								p.aiPreviewText = text
							} else {
								p.aiPreviewKey, p.aiPreviewText = "", ""
								p.aiNote = err.Error()
							}
						} else {
							p.aiNote = sk.Name + "：没有可读的 SKILL.md，无从预览"
						}
					}
				}
			})
			if p.aiPreviewKey != "" && strings.HasPrefix(p.aiPreviewKey, r.ClientID+"/") {
				ui.Column(c).FillWidth().Pad(space8).Radius(radius8).Background(c.Theme().Muted).Children(func() {
					for _, line := range strings.Split(strings.TrimRight(p.aiPreviewText, "\n"), "\n") {
						ui.Text(c, line).FontSize(c.Theme().Metrics.ScaledText(font12)).FillWidth()
					}
				})
			}
		}
	}
	p.aiLibSection(c)
	if p.aiNote != "" {
		ui.Wrap(c, p.aiNote).Muted()
	}
}

// libEntry / libClient 是技能库一行的对账现场（aiRefresh 里算好，逐帧只画）。
type libEntry struct {
	Skill   skilllib.Skill
	Clients []libClient
}

type libClient struct {
	ID, Name string
	St       skilllib.State
}

func shortClient(name string) string {
	if len(name) > 6 {
		return name[:6]
	}
	return name
}

// aiLibSection 画"归墟内置技能库"：库空也要明说怎么办（纪律 3）。
func (p *SettingsPanel) aiLibSection(c ui.C) {
	ui.Divider(c)
	ui.Text(c, fmt.Sprintf("归墟内置技能库（%d 枚）", len(p.aiLib))).Bold()
	if len(p.aiLib) == 0 {
		ui.Wrap(c, "库是空的：往源码 internal/skilllib/skills/ 放技能目录（一枚 = 一个含 SKILL.md 的子文件夹），"+
			"重新构建后这里就能一键分发到各客户端。").Muted()
		return
	}
	for _, e := range p.aiLib {
		ui.Row(c.Key("ai-lib-" + e.Skill.Name)).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			ui.Text(c, e.Skill.Name).Bold().Width(150).Ellipsis()
			ui.Text(c, e.Skill.Desc).Muted().Grow(1).Ellipsis()
			for _, cl := range e.Clients {
				key := "ai-lib-" + e.Skill.Name + "-" + cl.ID
				switch {
				case cl.St.Modified:
					Badge(c, cl.Name+"·改过", BadgeNeutral)
				case cl.St.Updatable:
					if button(c.Key(key), "更新"+cl.Name, buttonInline).Outline().Clicked() {
						p.aiLibAct(e.Skill.Name, cl.ID, "安装")
					}
				case cl.St.Installed:
					if button(c.Key(key), "卸载"+cl.Name, buttonInline).DestructiveOutline().Clicked() {
						p.aiLibAct(e.Skill.Name, cl.ID, "卸载")
					}
				default:
					if button(c.Key(key), "装到"+cl.Name, buttonInline).Outline().Clicked() {
						p.aiLibAct(e.Skill.Name, cl.ID, "安装")
					}
				}
			}
		})
	}
}

func (p *SettingsPanel) aiLibAct(name, clientID, kind string) {
	for _, r := range p.aiSkillRoots {
		if r.ClientID != clientID {
			continue
		}
		var (
			note string
			err  error
		)
		if kind == "安装" {
			note, err = skilllib.Install(name, r.Path)
		} else {
			note, err = skilllib.Uninstall(name, r.Path)
		}
		if err != nil {
			p.aiNote = name + " × " + r.ClientName + "：" + err.Error()
		} else {
			p.aiNote = name + " × " + r.ClientName + "：" + note
		}
	}
	p.aiRefresh()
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
	p.aiSwitches = mcp.ToolSwitches(p.Root())
	p.aiLib = nil
	for _, sk := range skilllib.List() {
		e := libEntry{Skill: sk}
		for _, r := range p.aiSkillRoots {
			if r.Exists {
				e.Clients = append(e.Clients, libClient{ID: r.ClientID, Name: shortClient(r.ClientName), St: skilllib.Check(sk, r.Path)})
			}
		}
		p.aiLib = append(p.aiLib, e)
	}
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
