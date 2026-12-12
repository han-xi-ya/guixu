package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/vivaui/viva/app"
	ui "github.com/vivaui/viva/ui"

	"guixu/internal/mcp"
	"guixu/internal/mcpwizard"
	"guixu/internal/spec"
)

// aiAccessSection 是"设置 → AI 接入"（口径对齐 hanxi）：MCP 的入口、接法、
// 工具面与授权真相全在这一屏。面板**只呈现不提供写闸**——portkill 开闸必须
// 机主手改文件（两把钥匙不同源，界面一键放行等于没有闸）。
func (p *SettingsPanel) aiAccessSection(c ui.C) {
	if p.aiRefresh() {
		// 进分区先扫一遍：exe 路径与授权文件都读一次，不逐帧碰盘。
	}
	exe := p.exePath
	if exe == "" {
		exe = "guixu.exe" // 查不到自身路径也要给出可用的形状（数据里不撒谎）
	}
	snippet := "{\n  \"mcpServers\": {\n    \"guixu\": {\n      \"command\": \"" +
		strings.ReplaceAll(exe, "\\", "/") + "\",\n      \"args\": [\"mcp\"]\n    }\n  }\n}"

	ui.Wrap(c, "归墟自带无头 MCP 服务：下方客户端点「接入」直接写进它自己的配置；"+
		"没建档的客户端（Cline 等）把片段贴进其 mcp 配置即可。客户端会自己拉起 guixu.exe mcp。").FillWidth()
	ui.Row(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
		ui.Text(c, "命令："+filepath.Base(exe)+" mcp").Muted().Grow(1).Ellipsis()
		if button(c.Key("ai-copy"), "复制接入配置", buttonInline).Outline().Clicked() {
			if err := app.SetClipboardText(snippet); err != nil {
				p.aiNote = "复制失败：" + err.Error()
			} else {
				p.aiNote = "接入配置已复制（含本机 exe 绝对路径）"
			}
		}
	})
	// 配置片段本体：等宽观感靠边框卡片 + 换行原文，viva 没有 pre 控件。
	ui.Column(c).FillWidth().Pad(space8).Radius(radius8).Background(c.Theme().Muted).Children(func() {
		for _, line := range strings.Split(snippet, "\n") {
			ui.Text(c, line).FontSize(c.Theme().Metrics.ScaledText(font12))
		}
	})

	// 一键接入（对齐 hanxi）：直接写客户端自己的配置文件，写前自动留备份；
	// 目录不存在 = 未检测到，钮收着——绝不凭空给人造配置目录。
	ui.Divider(c)
	ui.Text(c, "一键接入").Bold()
	ui.Wrap(c, "点「接入」把归墟写进该客户端自己的配置（原文件自动备份 "+".guixu-bak"+"）；客户端重启后生效。").Muted()
	for _, st := range p.aiClients {
		ui.Row(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			switch {
			case !st.Found:
				Badge(c, "未检测到", BadgeNeutral)
			case st.Attached:
				Badge(c, "已接入", BadgeAccent)
			default:
				Badge(c, "可接入", BadgeWarning)
			}
			ui.Text(c, st.Name).Width(110)
			ui.Text(c, st.Path).Muted().Grow(1).Ellipsis()
			if st.Found {
				if button(c.Key("ai-attach-"+st.ID), map[bool]string{true: "重新接入", false: "接入"}[st.Attached], buttonInline).Outline().Clicked() {
					note, err := mcpwizard.Attach(st.ID, p.exePath)
					if err != nil {
						p.aiNote = st.Name + "：" + err.Error()
					} else {
						p.aiNote = st.Name + "：" + note
					}
					p.aiRefresh()
				}
			}
		})
	}

	ui.Divider(c)
	ui.Text(c, "工具面（八枚名字 · 七件能力，portkill 二段算一件）").Bold()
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

	ui.Divider(c)
	ui.Text(c, "端口查杀双保险闸").Bold()
	accessPath := filepath.Join(p.Root(), "state", "mcp-access.json")
	switch {
	case p.aiAccessErr != "":
		ui.Wrap(c, "授权文件读不动："+p.aiAccessErr).Color(c.Theme().Danger)
	case p.aiPortkill:
		ui.Wrap(c, "已放行（mcp-access.json 的 portkill=true）。杀进程仍需客户端逐次确认一次性 token，"+
			"系统关键进程与归墟自身永久拒杀。").Color(c.Theme().Success)
	default:
		ui.Wrap(c, "默认全关：portkill 两件在 tools/list 里根本不出现，客户端看不见也调不动。").Muted()
	}
	ui.Wrap(c, "开/关闸都要机主手改这个文件（面板刻意不给开关——界面一键放行等于没有闸）："+
		`写 {"portkill": true} 放行，删键或 false 收回。`).Muted()
	ui.Row(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
		ui.Text(c, accessPath).Muted().Grow(1).Ellipsis()
		if p.OnOpenDataDir != nil && button(c.Key("ai-open"), "打开所在目录", buttonInline).Outline().Clicked() {
			if err := p.OnOpenDataDir(filepath.Dir(accessPath)); err != nil {
				p.aiNote = "打开目录失败：" + err.Error()
			} else {
				p.aiNote = "已打开 state 目录"
				p.aiRefresh() // 机主可能就是去改文件，回来这屏要跟上
			}
		}
	})
	if p.aiNote != "" {
		ui.Wrap(c, p.aiNote).Muted()
	}
}

// aiRefresh 重读自身路径与授权文件；返回是否执行了扫描（进分区/切回时各一次）。
func (p *SettingsPanel) aiRefresh() bool {
	if p.exePath == "" {
		if ex, err := os.Executable(); err == nil {
			p.exePath = ex
		}
	}
	p.aiClients = mcpwizard.Detect(p.exePath)
	p.aiPortkill, p.aiAccessErr = false, ""
	data, err := os.ReadFile(filepath.Join(p.Root(), "state", "mcp-access.json"))
	if err != nil {
		if !os.IsNotExist(err) {
			p.aiAccessErr = err.Error()
		}
		return true
	}
	var doc map[string]bool
	if err := json.Unmarshal(data, &doc); err != nil {
		p.aiAccessErr = err.Error()
		return true
	}
	// 键名走 spec 单源（判据：功能名只许 spec 一处硬编码）。
	p.aiPortkill = doc[spec.FeaturePortKill]
	return true
}
