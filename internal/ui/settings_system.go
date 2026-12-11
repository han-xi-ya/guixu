package ui

import (
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

type systemManagementState struct {
	OnOpenSystemTool func(string) error
	PostSystemResult func(func())
	systemNote       string
	toolNoteID       string
	toolNote         string
	testPending      bool
	systemToasts     ui.Toaster
}

type systemTool struct{ id, name, detail, action string }

var systemToolRows = [...]systemTool{
	{"hosts", "系统 hosts 文件", "域名映射 · System32\\drivers\\etc\\hosts", "用记事本打开"},
	{"network", "网络适配器管理", "ncpa.cpl · 查看网络连接", "打开网络连接"},
	{"env", "系统环境变量", "查看或编辑 Path 与用户、系统变量", "打开环境变量"},
	{"control", "控制面板", "Windows 经典控制面板主页", "打开控制面板"},
	{"regedit", "注册表编辑器", "可能需要管理员确认；修改前建议导出目标项", "打开注册表"},
	{"firewall", "Windows 防火墙", "防火墙放行规则与通知配置", "打开防火墙"},
	{"compmgmt", "计算机管理", "可能需要管理员确认；查看服务、设备和磁盘", "打开计算机管理"},
}

// systemManagement 把每个系统工具画成一张独立卡片（竖排，对齐全站卡片语言），
// 通知测试单独一张卡；不再是一张大卡片里塞一串纯文本行。
func (p *SettingsPanel) systemManagement(c ui.C) {
	ui.Wrap(c, "仅打开 Windows 自带的管理界面，不代你修改系统配置。").Muted()
	if p.OnOpenSystemTool != nil {
		ui.Grid(c.Key("system-tools"), 260).FillWidth().Gap(space8).Children(func() {
			for _, row := range systemToolRows {
				p.systemToolCard(c.Key("tool:"+row.id), row)
			}
		})
	}
	p.systemNotifyTestCard(c)
}

// systemToolCard 是一个系统工具卡片：名称 + 说明 + 打开钮 + 该钮的操作反馈。
func (p *SettingsPanel) systemToolCard(c ui.C, row systemTool) {
	ui.Column(c).FillWidth().Pad(space12).Gap(space4).Radius(radius12).
		Background(c.Theme().Card).Border(1, c.Theme().Border).Shadow(ui.ShadowXS).Children(func() {
		ui.Text(c, row.name).Bold()
		ui.Wrap(c, row.detail).Muted()
		if button(c.Key("open"), row.action, buttonToolbar).Outline().Clicked() {
			p.toolNoteID = row.id
			if err := p.OnOpenSystemTool(row.id); err != nil {
				p.toolNote = "打开" + row.name + "失败：" + err.Error()
			} else {
				p.toolNote = "已请求打开" + row.name
			}
		}
		if p.toolNoteID == row.id {
			ui.Wrap(c, p.toolNote)
		}
	})
}

// systemNotifyTestCard 是通知通道测试卡片（前台卡片 / 延迟后台气泡）。
func (p *SettingsPanel) systemNotifyTestCard(c ui.C) {
	ui.Column(c.Key("notify-test")).FillWidth().Pad(space12).Gap(space8).Radius(radius12).
		Background(c.Theme().Card).Border(1, c.Theme().Border).Shadow(ui.ShadowXS).Children(func() {
		ui.Text(c, "通知通道测试").FontSize(c.Theme().Metrics.ScaledText(font16)).Bold()
		ui.Flow(c).FillWidth().Gap(space8).Children(func() {
			if button(c.Key("foreground"), "前台卡片", buttonToolbar).Outline().Clicked() {
				p.systemToasts.Show("归墟通知测试", "前台卡片已显示。", ui.ToastInfo)
			}
			if p.PostSystemResult != nil && !p.testPending && button(c.Key("background"), "4 秒后后台气泡", buttonToolbar).Outline().Clicked() {
				p.testPending = true
				p.systemNote = "请在 4 秒内最小化窗口，检查 Windows 是否显示测试通知。"
				post := p.PostSystemResult
				time.AfterFunc(4*time.Second, func() {
					err := app.SendNotification(app.Notification{Title: "归墟通知测试", Body: "这是延迟 4 秒发送的系统通知。"})
					post(func() {
						p.testPending = false
						p.systemNote = "已向 Windows 发送测试通知；是否弹出取决于系统通知设置。"
						if err != nil {
							p.systemNote = "发送测试通知失败：" + err.Error()
						}
					})
				})
			}
		})
		if p.systemNote != "" {
			ui.Wrap(c, p.systemNote)
		}
		ui.Toasts(c, &p.systemToasts)
	})
}
