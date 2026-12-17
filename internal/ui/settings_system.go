package ui

import (
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"guixu/internal/systemtool"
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

// systemManagement 把每个系统工具画成一张独立卡片（竖排，对齐全站卡片语言），
// 通知测试单独一张卡；不再是一张大卡片里塞一串纯文本行。
func (p *SettingsPanel) systemManagement(c ui.C) {
	ui.Wrap(c, "仅打开 Windows 自带的管理界面，不代你修改系统配置。").Muted()
	if p.OnOpenSystemTool != nil {
		ui.Grid(c.Key("system-tools"), 260).FillWidth().Gap(space8).Children(func() {
			for row := range systemtool.Catalog() {
				p.systemToolCard(c.Key("tool:"+row.ID), row)
			}
		})
	}
	p.systemNotifyTestCard(c)
}

// systemToolCard 是一个系统工具卡片：名称 + 说明 + 打开钮 + 该钮的操作反馈。
func (p *SettingsPanel) systemToolCard(c ui.C, row systemtool.Tool) {
	ui.Column(c).FillWidth().Pad(space12).Gap(space4).Radius(radius12).
		Background(c.Theme().Card).Border(1, c.Theme().Border).Shadow(ui.ShadowXS).Children(func() {
		ui.Text(c, row.Name).Bold()
		ui.Wrap(c, row.Detail).Muted()
		if button(c.Key("open"), row.Action, buttonToolbar).Outline().Clicked() {
			p.toolNoteID = row.ID
			if err := p.OnOpenSystemTool(row.ID); err != nil {
				p.toolNote = "打开" + row.Name + "失败：" + err.Error()
			} else {
				p.toolNote = "已请求打开" + row.Name
			}
		}
		if p.toolNoteID == row.ID {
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
