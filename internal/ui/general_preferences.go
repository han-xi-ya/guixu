package ui

import (
	"fmt"
	"sync"

	"github.com/vivaui/viva/ui"
)

type GeneralPreferenceState struct {
	TrayAvailable       bool
	TrayError           string
	OnRetentionChanged  func()
	LogError            string
	traySeen, drawnTray bool
}

// Only mounted windows have runtime capabilities. Remove the binding when
// the native event loop exits; detached settings panels stay read-only here.
var generalWindows sync.Map // *SettingsPanel -> *GeneralPreferenceState

func (p *SettingsPanel) BindGeneralWindow(state *GeneralPreferenceState) func() {
	generalWindows.Store(p, state)
	return func() { generalWindows.CompareAndDelete(p, state) }
}

type generalWindow struct {
	*SettingsPanel
	*GeneralPreferenceState
}

func (p *SettingsPanel) generalWindow() generalWindow {
	value, _ := generalWindows.Load(p)
	state, _ := value.(*GeneralPreferenceState)
	if state == nil {
		state = &GeneralPreferenceState{}
	}
	return generalWindow{p, state}
}

// generalStartup 画"开机与退出"卡：开机自启 + 关闭窗口行为。
func (p *SettingsPanel) generalStartup(c ui.C) {
	p.generalWindow().renderStartup(c)
}

// generalNotifyLog 画"通知与日志"卡：任务通知 + 脱敏日志保留期。
func (p *SettingsPanel) generalNotifyLog(c ui.C) {
	p.generalWindow().renderNotifyLog(c)
}

func (p generalWindow) renderStartup(c ui.C) {
	ui.Text(c, "开机自启").Bold()
	p.autostartSection(c.Key("autostart"))
	ui.Divider(c)
	ui.Text(c, "桌面快捷方式").Bold()
	ui.Wrap(c, "在桌面放一枚「归墟」快捷方式，指向当前这台归墟本体；托管软件的快捷方式在各自管理页创建。").Muted()
	if p.OnEnsureSelfLink == nil {
		ui.Wrap(c, "当前环境无法创建快捷方式。").Muted()
	} else if button(c.Key("self-link"), "创建桌面快捷方式", buttonToolbar).Outline().Clicked() {
		p.applySelfLink()
	}
	if p.selfLinkNote != "" {
		ui.Wrap(c, p.selfLinkNote)
	}
	ui.Divider(c)
	ui.Text(c, "关闭窗口").Bold()
	if p.TrayAvailable {
		if !p.traySeen {
			p.traySeen, p.drawnTray = true, p.Prefs.CloseToTray
		}
		ui.Switch(c.Key("tray"), &p.Prefs.CloseToTray, "关闭窗口时留在系统托盘")
		if p.drawnTray != p.Prefs.CloseToTray {
			p.drawnTray = p.Prefs.CloseToTray
			p.record()
			p.savedFor = "tray"
		}
		ui.Wrap(c, "留在托盘时，点击图标恢复窗口，或右键选择退出。").Muted()
		if p.savedFor == "tray" {
			ui.Wrap(c, p.saved)
		}
	} else {
		ui.Wrap(c, "系统托盘不可用，关闭窗口会退出归墟。"+p.TrayError).Muted()
	}
}

func (p generalWindow) renderNotifyLog(c ui.C) {
	ui.Text(c, "任务通知").Bold()
	p.notifySection(c.Key("notifications"))
	ui.Divider(c)
	ui.Text(c, "脱敏日志").Bold()
	if p.OnRetentionChanged == nil {
		ui.Wrap(c, "当前未接入本地日志。").Muted()
		if p.LogError != "" {
			ui.Wrap(c, p.LogError).Color(c.Theme().Danger)
		}
		return
	}
	ui.Wrap(c, "仅记录归墟窗口事件及时间，不记录用户名、路径、命令或操作内容。").Muted()
	days := p.Prefs.RetentionDays()
	ui.Flow(c.Key("retention")).FillWidth().Gap(space8).Children(func() {
		ui.Text(c, fmt.Sprintf("保留 %d 天（1–90 天）", days))
		if days > 1 && button(c.Key("less"), "减少一天", buttonToolbar).Outline().Clicked() {
			days--
		}
		if days < 90 && button(c.Key("more"), "增加一天", buttonToolbar).Outline().Clicked() {
			days++
		}
	})
	if days != p.Prefs.RetentionDays() {
		p.Prefs.LogRetentionDays = days
		p.record()
		p.savedFor = "retention"
		p.OnRetentionChanged()
	}
	if p.savedFor == "retention" {
		ui.Wrap(c, p.saved)
	}
	if p.LogError != "" {
		ui.Wrap(c, p.LogError).Color(c.Theme().Danger)
	}
}
