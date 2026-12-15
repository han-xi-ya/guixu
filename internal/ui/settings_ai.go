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

// aiAccessSection 是"设置 → AI 接入"（机主 2026-12-12 两轮裁定：先 B 案合卡，
// 再按内容切四页签）：客户端 / 技能库 / 工具与授权 / 台账与片段。
// 面板只读授权状态，开闸必须机主手改文件（两把钥匙不同源）。
func (p *SettingsPanel) aiAccessSection(c ui.C) {
	if !p.aiScanned {
		p.aiRefresh()
		p.aiScanned = true
	}
	if p.aiTab == "" {
		p.aiTab = "客户端"
	}
	ui.Flow(c.Key("ai-tabs")).FillWidth().Gap(space4).Children(func() {
		for _, tab := range [...]string{"客户端", "技能库", "工具与授权", "台账与片段"} {
			b := button(c.Key("ai-tab-"+tab), tab, buttonToolbar)
			if p.aiTab != tab {
				b.Outline()
			}
			if b.Clicked() {
				p.aiTab, p.aiNote = tab, ""
			}
		}
	})
	switch p.aiTab {
	case "技能库":
		p.aiLibSection(c)
	case "工具与授权":
		p.aiSurfaceTab(c)
	case "台账与片段":
		p.aiLedgerTab(c)
	default:
		p.aiClientsSection(c)
	}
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
			// 已接服务清单：这家客户端配置里登记的全部 MCP（台账的正向转置，
			// 逐帧只查 aiRefresh 缓存的表）。未检测到配置目录就不猜，整行不画。
			if cd.hasSt && cd.st.Found {
				rows := p.aiClientServers[cd.id]
				ui.Row(g.Key("sv")).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
					ui.Text(g, fmt.Sprintf("已接 %d 枚", len(rows))).Muted().Width(72)
					if len(rows) == 0 {
						ui.Text(g, "配置里没登记任何 MCP 服务").Muted().Grow(1).Ellipsis()
						return
					}
					ui.Flow(g).Grow(1).Gap(space4).Items(ui.Center).Children(func() {
						for _, sv := range rows {
							tone := BadgeAccent
							switch {
							case sv.URL != "":
								tone = BadgeNeutral // 远程型不判本机程序
							case !sv.Found:
								tone = BadgeDanger
							case sv.HasEnv:
								tone = BadgeWarning
							}
							Badge(g.Key("sv-"+sv.Name), sv.Name, tone)
						}
					})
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

// aiSurfaceTab 画"工具与授权"页签：七件工具一行一件，说明与开关同排，不再另列工具面。
func (p *SettingsPanel) aiSurfaceTab(c ui.C) {
	ui.Wrap(c, "归墟 MCP 对外提供七件工具。关掉后客户端调用会被如实拒绝；每次调用现读，即时生效。").FillWidth()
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
			ui.Text(c, sw.Name).Width(120).Ellipsis()
			ui.Text(c, sw.Desc).Muted().Grow(1).Ellipsis()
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
	ui.Wrap(c, "portkill 的杀伤另有双保险：系统关键进程与归墟自身永久拒杀；"+
		"授权文件坏掉时只有 portkill 按关处理（fail-closed），其余工具默认全开不受连坐。").Muted()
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

// aiLedgerTab 画"台账与片段"页签：本机各客户端配置里登记的 MCP 服务汇总 + 手动接入兜底。
func (p *SettingsPanel) aiLedgerTab(c ui.C) {
	ui.Text(c, fmt.Sprintf("本机 MCP 服务台账（%d 枚）", len(p.aiServers))).Bold()
	ui.Wrap(c, "从各客户端配置文件只读汇总，不只 guixu 自家：command 在本机是否落位、都被谁登记了；"+
		"带 env/headers 的条目可能含密钥，台账只出旗标不出值。").Muted().FillWidth()
	if len(p.aiServers) == 0 {
		ui.Wrap(c, "各客户端配置里还没登记任何 MCP 服务。").Muted().FillWidth()
	}
	for _, sv := range p.aiServers {
		ui.Row(c.Key("ai-server-" + sv.Name)).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			label := sv.Name
			if sv.Name == mcpwizard.ServerName {
				label = "自家 " + label
			}
			ui.Text(c, label).Bold().Width(104).Ellipsis()
			// 一行只出一枚最要紧的状态章：缺程序压过含密旗标，窄屏不叠章挤字。
			switch {
			case sv.URL != "":
				break
			case !sv.Found:
				Badge(c, "程序缺失", BadgeDanger).Shrink(0)
			case sv.HasEnv:
				Badge(c, "含 env", BadgeWarning).Shrink(0)
			}
			target := sv.Command
			if sv.URL != "" {
				target = sv.URL
			}
			if sv.Args != "" {
				target += " " + sv.Args
			}
			ui.Text(c, target).Muted().Grow(1).Ellipsis()
			ui.Text(c, joinClients(sv.Clients)).Muted().Width(104).Ellipsis().
				FontSize(c.Theme().Metrics.ScaledText(font11))
		})
	}
	ui.Divider(c)
	ui.Text(c, "手动接入片段").Bold()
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

// libEntry / libClient 是技能库一行的对账现场（aiRefresh 里算好，逐帧只画）。
// libClient 带 MCP 侧的现场（Found/Attached），卡片才能就地给出"接入+装"的组合动作。
type libEntry struct {
	Skill   skilllib.Skill
	Clients []libClient
}

type libClient struct {
	ID, Name    string
	St          skilllib.State
	MCPFound    bool
	MCPAttached bool
}

// aiLibSection 画"归墟内置技能库"：一枚技能一张卡——名字、口径（文件数+哈希）、
// 全量 description、MCP 搭配声明，然后逐客户端一行：落地状态 × MCP 接入状态，
// 动作就地给出。requires-mcp 的技能在未接 MCP 的客户端上标"接入 MCP+装技能"，
// 归墟代机主先接自家 MCP——成套的东西不该让人拼两次。库空也要明说怎么办（纪律 3）。
func (p *SettingsPanel) aiLibSection(c ui.C) {
	ui.Text(c, fmt.Sprintf("归墟内置技能库（%d 枚）", len(p.aiLib))).Bold()
	if len(p.aiLib) == 0 {
		ui.Wrap(c, "库是空的：往源码 internal/skilllib/skills/ 放技能目录（一枚 = 一个含 SKILL.md 的子文件夹），"+
			"重新构建后这里就能一键分发到各客户端。").Muted()
		return
	}
	for _, e := range p.aiLib {
		Card(c.Key("ai-lib-" + e.Skill.Name)).Children(func() {
			ui.Row(c.Key("ai-lib-head-" + e.Skill.Name)).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
				ui.Text(c, e.Skill.Name).Bold()
				Badge(c, fmt.Sprintf("%d 文件", e.Skill.Files), BadgeNeutral)
				if e.Skill.RequiresMCP {
					Badge(c, "搭配 MCP", BadgeAccent)
				}
				ui.Spacer(c).Grow(1)
				ui.Text(c, "哈希 "+e.Skill.Hash[:8]).Muted().
					FontSize(c.Theme().Metrics.ScaledText(font11))
			})
			ui.Wrap(c, e.Skill.Desc).Muted().FillWidth()
			if e.Skill.RequiresMCP {
				ui.Wrap(c, "这枚技能靠归墟 MCP 工具取证干活：MCP 没接入的客户端，装的时候归墟会顺手补上接入；"+
					"没补也装得成，技能自动降级为 PowerShell 兜底口径，只是不如成套利索。").Muted().FillWidth()
			}
			if len(e.Clients) == 0 {
				ui.Wrap(c, "没探到任何客户端技能目录——装撤无处落地。先接好客户端，再回本区重扫。").Muted().FillWidth()
			}
			for _, cl := range e.Clients {
				ui.Row(c.Key("ai-lib-act-" + e.Skill.Name + "-" + cl.ID)).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
					ui.Text(c, cl.Name).Width(112).Ellipsis()
					switch {
					case cl.St.Modified:
						Badge(c, "本机改过", BadgeWarning)
					case cl.St.Updatable:
						Badge(c, "可更新", BadgeWarning)
					case cl.St.Installed:
						Badge(c, "已装", BadgeAccent)
					default:
						Badge(c, "未装", BadgeNeutral)
					}
					if e.Skill.RequiresMCP {
						switch {
						case !cl.MCPFound:
							Badge(c, "MCP 未建档", BadgeNeutral)
						case cl.MCPAttached:
							Badge(c, "MCP 已接入", BadgeAccent)
						default:
							Badge(c, "MCP 未接入", BadgeWarning)
						}
					}
					switch {
					case cl.St.Modified:
						ui.Text(c, "拒覆盖拒删除——人工处置后可再操作").Muted().Grow(1).
							FontSize(c.Theme().Metrics.ScaledText(font11))
					case cl.St.Installed:
						ui.Spacer(c).Grow(1)
						if cl.St.Updatable {
							if button(c.Key("ai-lib-update-"+e.Skill.Name+"-"+cl.ID), "更新", buttonInline).Outline().Clicked() {
								p.aiLibAct(e, cl.ID, "安装")
							}
						}
						if e.Skill.RequiresMCP && cl.MCPFound && !cl.MCPAttached {
							if button(c.Key("ai-lib-mcp-"+e.Skill.Name+"-"+cl.ID), "接入 MCP", buttonInline).Outline().Clicked() {
								p.aiLibAct(e, cl.ID, "接入")
							}
						}
						if button(c.Key("ai-lib-remove-"+e.Skill.Name+"-"+cl.ID), "卸载", buttonInline).DestructiveOutline().Clicked() {
							p.aiLibAct(e, cl.ID, "卸载")
						}
					default:
						ui.Spacer(c).Grow(1)
						label := "装技能"
						if e.Skill.RequiresMCP && cl.MCPFound && !cl.MCPAttached {
							label = "接入 MCP+装技能"
						}
						if button(c.Key("ai-lib-install-"+e.Skill.Name+"-"+cl.ID), label, buttonInline).Outline().Clicked() {
							p.aiLibAct(e, cl.ID, "安装")
						}
					}
				})
			}
		})
	}
}

// aiLibAct 是卡片动作的落点："安装"对 requires-mcp 的技能先代接 MCP 再写档，
// 两段结果各报各的——部分失败不演全绿。
func (p *SettingsPanel) aiLibAct(e libEntry, clientID, kind string) {
	for _, r := range p.aiSkillRoots {
		if r.ClientID != clientID {
			continue
		}
		var parts []string
		if kind == "安装" && e.Skill.RequiresMCP && !mcpAttachedFor(p.aiClients, clientID) {
			if note, err := mcpwizard.Attach(clientID, p.exePath); err != nil {
				parts = append(parts, "MCP 接入失败（"+err.Error()+"）——技能继续装，未接时走降级口径")
			} else {
				parts = append(parts, "MCP："+note)
			}
		}
		var (
			note string
			err  error
		)
		switch kind {
		case "卸载":
			note, err = skilllib.Uninstall(e.Skill.Name, r.Path)
		case "接入":
			note, err = mcpwizard.Attach(clientID, p.exePath)
		default:
			note, err = skilllib.Install(e.Skill.Name, r.Path)
		}
		if err != nil {
			note = err.Error()
		}
		parts = append(parts, note)
		p.aiNote = r.ClientName + " · " + e.Skill.Name + "：" + strings.Join(parts, "；")
	}
	p.aiRefresh()
}

// joinClients 把登记方列表折成一行小字：取客户端名首词（"Claude Code"→"Claude"），
// 全列不抢行——登记方只是溯源摘要，完整名在客户端行与配置路径里。
func joinClients(names []string) string {
	parts := make([]string, 0, len(names))
	for _, n := range names {
		w := n
		if i := strings.IndexAny(w, " "); i > 0 {
			w = w[:i]
		}
		parts = append(parts, w)
	}
	return strings.Join(parts, "·")
}

// mcpAttachedFor 按客户端 ID 查 MCP 接入现场（aiClients 是 detect 的快照，逐帧不重扫）。
func mcpAttachedFor(clients []mcpwizard.Status, id string) bool {
	for _, st := range clients {
		if st.ID == id {
			return st.Attached
		}
	}
	return false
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
	p.aiServers = mcpwizard.ScanServers()
	p.aiClientServers = mcpwizard.ClientServers()
	p.aiSwitches = mcp.ToolSwitches(p.Root())
	p.aiLib = nil
	for _, sk := range skilllib.List() {
		e := libEntry{Skill: sk}
		for _, r := range p.aiSkillRoots {
			if r.Exists {
				lc := libClient{ID: r.ClientID, Name: r.ClientName, St: skilllib.Check(sk, r.Path)}
				for _, st := range p.aiClients {
					if st.ID == r.ClientID {
						lc.MCPFound, lc.MCPAttached = st.Found, st.Attached
					}
				}
				e.Clients = append(e.Clients, lc)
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
