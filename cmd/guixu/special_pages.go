package main

// 装配层页表单一来源：主窗口（runGUI）与端到端验收（TestUIAcceptance）共用同一张表。
// 加一行功能页，验收自动多盖一页；漏配视图在这里当场炸，不留“上线了但没人测过”的缝。

import (
	"context"

	vivaapp "github.com/vivaui/viva/app"
	vivaui "github.com/vivaui/viva/ui"

	"guixu/internal/spec"
	"guixu/internal/ui"
)

// featurePages 是功能页名录（id/标题/分类；视图由装配方注入）。
var featurePages = []softwarePage{
	{spec.FeatureQuickwheel, "快捷轮盘", "desktop", nil},
	{spec.FeatureTaskbarTB, "任务栏透明", "desktop", nil},
	{spec.FeatureNettest, "网络测试", "network", nil},
	{spec.FeatureSpeedtest, "测网速", "network", nil},
	{spec.FeatureLan, "局域网扫描", "network", nil},
	{spec.FeaturePublicIP, "IP 查看", "network", nil},
	{spec.FeatureWiFi, "Wi-Fi 密码", "network", nil},
	{spec.FeaturePortKill, "释放端口", "network", nil},
	{spec.FeaturePortscan, "端口探测", "network", nil},
	{spec.FeatureFileshare, "局域网快传", "network", nil},
	{spec.FeatureSysInfo, "电脑系统信息", "system", nil},
	{spec.FeatureEnvCheck, "环境检查", "developer", nil},
	{spec.FeatureAICLI, "AI 命令行", "developer", nil},
	{spec.FeatureTerminal, "内置终端", "developer", nil},
	{spec.FeatureJSON, "JSON 格式化", "developer", nil},
	{spec.FeatureQRCode, "二维码生成", "developer", nil},
	{spec.AppFrpc, "frpc 穿透", "network", nil},
	{spec.FeatureWechat, "微信 ClawBot", "network", nil},
	{spec.FeatureWSL, "WSL 子系统", "system", nil},
}

// specialAssembly 是装配层的非托管页表 + 主窗口正文路由。
type specialAssembly struct {
	pages []softwarePage
	// body 画 shell 当前选中的页：功能页走注入视图，托管页走托管界面，设置与工作台各归各位。
	body func(c vivaui.C)
}

// assembleSpecialPages 按名录拼功能页 + 包页 + 安装页 + 归档页，并接管 Wi-Fi 页的
// “离开即弃（含缓存密码）”生命周期：视图按访问惰性构建，navigate away 即取消上下文。
func assembleSpecialPages(
	life context.Context,
	m *ui.Model,
	settings *ui.SettingsPanel,
	shell *ui.Shell,
	inv *vivaapp.Invalidator,
	views func(id string, pageLife context.Context) func(vivaui.C),
) specialAssembly {
	var pages []softwarePage
	var wifiCache func(vivaui.C)
	var wifiCancel context.CancelFunc
	for _, f := range featurePages {
		page := f
		if f.id == spec.FeatureWiFi {
			page.view = func(c vivaui.C) {
				if wifiCache == nil {
					ctx, cancel := context.WithCancel(life)
					wifiCancel = cancel
					wifiCache = views(f.id, ctx)
				}
				wifiCache(c)
			}
		} else {
			page.view = views(f.id, life)
			if page.view == nil {
				panic("功能页缺少视图：" + f.id)
			}
		}
		pages = append(pages, page)
	}
	pages = append(pages, windowsPackagePages(inv)...)
	pages = append(pages, installerPages(inv)...)
	pages = append(pages, archivePages(m, inv)...)
	lastPage := ui.Page(-1) // 首帧必发页变沿，与"进页作废快照"同口径
	body := func(c vivaui.C) {
		current, id := shell.Selection()
		if current != lastPage {
			// 页变沿：进设置页作废 AI 现场快照（机主可能刚在托管页接入过），
			// 只在变的那一帧做一次，不逐帧扫客户端大档。
			if current == ui.PageSettings {
				settings.Enter()
			}
			lastPage = current
		}
		if wifiCancel != nil && (current != ui.PageHosted || id != spec.FeatureWiFi) {
			wifiCancel()
			wifiCache, wifiCancel = nil, nil
		}
		switch current {
		case ui.PageHosted:
			// 侧栏点进来的那一家要变成清单的选中行，否则托管页是一片空白。
			if id != "" {
				for _, page := range pages {
					if page.id == id {
						page.view(c.Key(id))
						return
					}
				}
				m.Select(id)
			}
			if m.SelectedID() == "" {
				vivaui.Text(c, "请从侧栏或工作台选择软件。").Muted()
				return
			}
			m.Hosted(c)
		case ui.PageSettings:
			settings.Page(c)
		default:
			m.Page(c, func(id string) { shell.Select(id, ui.PageHosted) })
		}
	}
	return specialAssembly{pages: pages, body: body}
}
