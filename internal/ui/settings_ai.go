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

// aiAccessSection 是"设置 → AI 接入"（机主 2026-12-12 裁定 B 案改版）：
// 按**客户端**切页 → 按**客户端**切卡——每枚卡片把 MCP 接入现场与技能目录
// 现场装进同一帧，动作就地完成；技能库、工具开关、服务台账、手动片段是
// 全局块，收在客户端卡之后。面板只读授权状态，开闸必须机主手改文件
// （两把钥匙不同源）。
func (p *SettingsPanel) aiAccessSection(c ui.C) {
	if !p.aiScanned {
		p.aiRefresh()
		p.aiScanned = true
	}
	ui.Wrap(c, "一枚 AI 客户端一张卡：MCP 接没接上、技能装了几枚、路径在哪、下一步做什么，同帧看全。"+
		"归墟自家的工具面、技能库与服务台账属于全局，收在卡片之后。").FillWidth()
	p.aiClientsSection(c)
	ui.Divider(c)
	p.aiLibSection(c)
	ui.Divider(c)
	p.aiGlobalSection(c)
	if p.aiNote != "" {
		ui.Wrap(c, p.aiNote).Muted()
	}
}

// aiClientsSection 画"每客户端一卡"：数据来自 MCP 现场（aiClients）与技能目录
// 现场（aiSkillRoots）按客户端 ID 合并——只在一边出现的客户端也成卡，缺的那半
// 如实标"未检测到"。
func (p *SettingsPanel) aiClientsSection(c ui.C) {
	type card struct {
		id, name string
		st       mcpwizard.Status
		hasSt    bool
		root     mcpwizard.SkillRoot
		hasRoot  bool
	}
	cards := make([]card, 0, len(p.aiClients)+len(p.aiSkillRoots))
	seen := map[string]bool{}
	for _, st := range p.aiClients {
		cards = append(cards, card{id: st.ID, name: st.Name, st: st, hasSt: true})
		seen[st.ID] = true
	}
	for _, r := range p.aiSkillRoots {
		if seen[r.ClientID] {
			for i := range cards {
				if cards[i].id == r.ClientID {
					cards[i].root, cards[i].hasRoot = r, true
				}
			}
			continue
		}
		cards = append(cards, card{id: r.ClientID, name: r.ClientName, root: r, hasRoot: true})
	}
	ui.Text(c, fmt.Sprintf("客户端（%d）", len(cards))).Bold()
	if len(cards) == 0 {
		ui.Wrap(c, "没探到任何 AI 客户端的踪迹——装了 Claude Code / Codex / omp 之类再来，或用下方手动片段。").Muted()
		return
	}
	for _, cd := range cards {
		g := c.Key("ai-card-" + cd.id)
		Card(g).Children(func() {
			// 卡头：名字 + 两枚状态章（MCP × 技能）。
			ui.Row(g.Key("head")).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
				ui.Text(g, cd.name).Bold().FontSize(c.Theme().Metrics.ScaledText(font16))
				switch {
				case !cd.hasSt || !cd.st.Found:
					Badge(c, "MCP 未检测到", BadgeNeutral)
				case cd.st.Attached:
					Badge(c, "MCP 已接入", BadgeAccent)
				default:
					Badge(c, "MCP 可接入", BadgeWarning)
				}
				switch {
				case !cd.hasRoot:
					Badge(c, "技能目录未知", BadgeNeutral)
				case !cd.root.Exists:
					Badge(c, "技能目录未见", BadgeNeutral)
				case len(cd.root.Skills) > 0:
					Badge(c, fmt.Sprintf("%d 枚技能", len(cd.root.Skills)), BadgeAccent)
				default:
					Badge(c, "空目录", BadgeNeutral)
				}
			})
			// MCP 行：配置路径 + 接入动作。
			if cd.hasSt {
				ui.Row(g.Key("mcp")).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
					ui.Text(g, "MCP 配置").Muted().Width(72)
					ui.Text(g, cd.st.Path).Mono().Muted().Grow(1).Ellipsis()
					if cd.st.Found {
						if !cd.st.Attached {
							if button(g.Key("attach"), "接入", buttonInline).Clicked() {
								p.aiAct(cd.st, "接入")
							}
						} else {
							if button(g.Key("reattach"), "重新接入", buttonInline).Outline().Clicked() {
								p.aiAct(cd.st, "接入")
							}
							if button(g.Key("detach"), "取消接入", buttonInline).DestructiveOutline().Clicked() {
								p.aiAct(cd.st, "取消")
							}
						}
					}
				})
			}
			// 技能目录行：路径（推导位标注）+ 打开。
			if cd.hasRoot {
				ui.Row(g.Key("root")).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
					ui.Text(g, "技能目录").Muted().Width(72)
					ui.Text(g, cd.root.Path).Mono().Muted().Grow(1).Ellipsis()
					if cd.root.Derived {
						ui.Text(g, "推导位").Muted().FontSize(c.Theme().Metrics.ScaledText(font11))
					}
					if cd.root.Exists && p.OnOpenDataDir != nil && button(g.Key("open"), "打开", buttonInline).Outline().Clicked() {
						if err := p.OnOpenDataDir(cd.root.Path); err != nil {
							p.aiNote = "打开目录失败：" + err.Error()
						}
					}
				})
			}
			// 已装技能 chips：点开就地预览 SKILL.md；无效档如实标缺档。
			if cd.hasRoot && cd.root.Exists && len(cd.root.Skills) > 0 {
				ui.Flow(g.Key("chips")).FillWidth().Gap(6).Items(ui.Center).Children(func() {
					for _, sk := range cd.root.Skills {
						key := cd.id + "/" + sk.Name
						label := map[bool]string{true: sk.Name, false: sk.Name + "（缺 SKILL.md）"}[sk.Valid]
						b := button(g.Key("pick-"+key), label, buttonInline)
						if p.aiPreviewKey != key {
							b.Outline() // 未选中描边，选中实心——与状态语义同向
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
				if p.aiPreviewKey != "" && strings.HasPrefix(p.aiPreviewKey, cd.id+"/") {
					ui.Column(g.Key("preview")).FillWidth().Pad(space8).Radius(radius8).Background(c.Theme().Muted).Children(func() {
						for _, line := range strings.Split(strings.TrimRight(p.aiPreviewText, "\n"), "\n") {
							ui.Text(g, line).FontSize(c.Theme().Metrics.ScaledText(font12)).FillWidth()
						}
					})
				}
			}
		})
	}
}

// aiGlobalSection 收全局块：工具面与开关、本机 MCP 服务台账、手动接入片段。
func (p *SettingsPanel) aiGlobalSection(c ui.C) {
	// ── 工具面与开关 ─────────────────────────────────────────────
	if button(c.Key("ai-surface-toggle"), "归墟工具面与开关 "+toggleLabel2(p.aiSurfaceOpen), buttonToolbar).Outline().Clicked() {
		p.aiSurfaceOpen = !p.aiSurfaceOpen
	}
	if p.aiSurfaceOpen {
		for _, t := range mcp.Surface() {
			ui.Row(c.Key("ai-tool-" + t.Name)).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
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
		accessPath := filepath.Join(p.Root(), "state", "mcp-access.json")
		ui.Row(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			ui.Text(c, accessPath).Muted().Grow(1).Ellipsis()
			if p.OnOpenDataDir != nil && button(c.Key("ai-open"), "打开所在目录", buttonInline).Outline().Clicked() {
				if err := p.OnOpenDataDir(filepath.Dir(accessPath)); err != nil {
					p.aiNote = "打开目录失败：" + err.Error()
				}
			}
		})
	}

	// ── 手动接入片段：默认折叠，兜底才展开 ────────────────────────
	ui.Divider(c)
	toggleLabel := map[bool]string{true: "▾ 收起", false: "▸ 展开"}[p.aiSnippetOpen]
	if button(c.Key("ai-snippet-toggle"), "手动接入片段 "+toggleLabel, buttonInline).Outline().Clicked() {
		p.aiSnippetOpen = !p.aiSnippetOpen
		p.aiNote = ""
	}
	if p.aiSnippetOpen {
		exe := p.exePath
		if exe == "" {
			exe = "guixu.exe"
		}
		snippet := "{\n  \"mcpServers\": {\n    \"guixu\": {\n      \"command\": \"" +
			strings.ReplaceAll(exe, "\\", "/") + "\",\n      \"args\": [\"mcp\"]\n    }\n  }\n}"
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
}

	ui.Wrap(c, "扫描已建档客户端的技能目录（SKILL.md 约定）：看装了什么、点开直接预览正文。"+
		"归墟不自装说明书技能——MCP 接上后工具清单与用法由 tools/list 自带，重复建档只会过时。").FillWidth()
	p.aiLibSection(c)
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
