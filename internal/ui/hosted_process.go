package ui

import (
	"strconv"

	"github.com/vivaui/viva/ui"
)

type ProcessCommand func(done func(error))
type ProcessRow struct {
	Label string
	Stop  func(force bool, done func(error))
	Reset ProcessCommand
}
type ProcessView struct {
	Active       string
	StartBlocked string
	// Headless = 无驻留形态（spec.Process.Headless）：不画启动钮，一行说明代替。
	Headless bool
	Start    ProcessCommand
	// AskKill 是装配层的"结束进程前先确认"开关：每次动作前回真值；
	// nil 或真走确认闸，假才直接强杀。界面不认识设置存储本身。
	AskKill func() bool
	Rows    []ProcessRow
}
type ProcessPanel struct {
	Load          func(func(ProcessView, error))
	openVersions  func()
	recheck       func() // 动作/刷新后请求一次在场重查（装配层接线，未接则 nil）。
	view          ProcessView
	loaded, busy  bool
	confirm       int
	note, readErr string
	instances     []InstanceStatus
}

// Replace the panels on ledger reload: even a reinstall of the same version
// can change its executable. Pending reads then finish on detached panels.
func (m *Model) SetProcessLoader(load func(string, func(ProcessView, error))) {
	book := m.own
	panels := map[string]*ProcessPanel{}
	m.SetProcessPanel(func(c ui.C, id string) {
		if book != m.own {
			clear(panels)
			book = m.own
		}
		panel := panels[id]
		if panel == nil || !sameInstances(panel.instances, m.running[id]) {
			panel = &ProcessPanel{Load: func(done func(ProcessView, error)) { load(id, done) }}
			panel.instances = m.running[id]
			panel.openVersions = func() {
				m.hostedTab = managedVersions
			}
			panel.recheck = func() { m.requestPresenceRecheck(id) }
			panels[id] = panel
		}
		panel.View(c)
	})
}

func (p *ProcessPanel) refresh() {
	p.busy = true
	p.loaded = true
	p.confirm = 0
	// 动作落定或手点刷新：进程面板重读的同时喊 watcher 加急重查一次在场，
	// 顶部运行状态彽标与面板同口径跟上实测，不再各刷各的。
	if p.recheck != nil {
		p.recheck()
	}
	p.Load(func(v ProcessView, err error) {
		p.view = v
		p.busy = false
		p.readErr = ""
		if err != nil {
			p.readErr = "在场状态读取失败：" + err.Error()
		}
	})
}
func (p *ProcessPanel) run(action string, cmd ProcessCommand) {
	p.confirm = 0
	p.busy = true
	p.note = "正在" + action
	cmd(func(err error) {
		if err != nil {
			p.note = action + "失败：" + err.Error()
		} else {
			p.note = action + "请求已执行"
		}
		p.refresh()
	})
}
func (p *ProcessPanel) View(c ui.C) {
	if !p.loaded {
		p.refresh()
	}
	if p.note != "" {
		ui.Wrap(c, p.note)
	}
	if p.busy {
		if !p.view.Headless {
			button(c.Key("process-start"), "启动当前版", buttonToolbar).Disabled(true).Clicked()
		}
		ui.Wrap(c, "正在读取或更新在场状态…").Muted()
		return
	}
	if p.readErr == "" && len(p.view.Rows) == 0 {
		ui.Text(c, "未发现运行实例").Muted()
	}
	running := len(p.view.Rows) > 0
	if !running {
		// 没有实例行时才有单独一行：启动在左，"刷新"靠最右。
		// 有实例行时刷新挪进每行，与运行时长同一行。
		ui.Row(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			chooseVersion := p.openVersions != nil && p.view.Active == ""
			switch {
			case p.view.Headless:
				// 无驻留形态：没有"启动"这回事，一行说明代替按钮（引擎同口径拒 Start）。
				ui.Text(c, "无驻留形态：由命令行或智能体按需调用，归墟只管版本与落位").Muted().Grow(1)
			default:
				// 已在跑就别再画"启动当前版"：起第二份没意义，按钮只会被禁用占位。
				if button(c.Key("process-start"), "启动当前版", buttonToolbar).Disabled((!chooseVersion && p.view.Start == nil) || p.readErr != "").Clicked() {
					if chooseVersion {
						p.openVersions()
					} else {
						p.run("启动", p.view.Start)
					}
					return
				}
				ui.Row(c).Grow(1)
			}
			if button(c.Key("process-refresh"), "刷新", buttonToolbar).Outline().Clicked() {
				p.refresh()
			}
		})
		if p.busy {
			return
		}
	}
	if p.readErr != "" {
		ui.Wrap(c, p.readErr).Color(c.Theme().Danger)
		return
	}
	if p.view.StartBlocked != "" && !running {
		ui.Wrap(c, "无法启动："+p.view.StartBlocked).Muted()
	}
	for idx, row := range p.view.Rows {
		key := c.Key("process-" + strconv.Itoa(idx))
		ui.Divider(key)
		asking := p.confirm == idx+1
		if asking {
			ui.Wrap(key, "强制结束 "+row.Label+"？未保存的数据可能丢失。").Color(c.Theme().WarningColor())
		}
		// 一个运行实例一行说完：左边完整信息（Origin · 版本 + PID + 运行时长），
		// 右边靠齐 刷新 / 重设 / 正常退出 / 强制结束。原来的重复标签行已并入。
		ui.Row(key).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			ui.Flow(key).Gap(space8).Items(ui.Center).Grow(1).Children(func() {
				if inst, ok := p.rowInstance(idx); ok {
					instanceInfoCells(key, inst)
				} else {
					ui.Text(key, row.Label).Bold()
				}
			})
			if p.busy || (p.confirm != 0 && !asking) {
				return // 别行正在走确认闸，这帧动作区保持安静。
			}
			if asking {
				if button(key.Key("cancel"), "取消", buttonToolbar).Outline().Clicked() {
					p.confirm = 0
				} else if button(key.Key("confirm"), "确认强制结束", buttonToolbar).DestructiveOutline().Clicked() {
					p.run("强制结束", func(done func(error)) { row.Stop(true, done) })
				}
				return
			}
			if button(key.Key("refresh"), "刷新", buttonToolbar).Outline().Clicked() {
				p.refresh()
				return
			}
			if row.Stop == nil {
				return // 不可控退出方式的实例：这一行只有刷新。
			}
			if row.Reset != nil && button(key.Key("reset"), "重设任务栏状态", buttonToolbar).Outline().Clicked() {
				p.busy = true
				row.Reset(func(err error) {
					if err != nil {
						p.note = "重设请求失败：" + err.Error()
					} else {
						p.note = "重设请求已送达，无法确认任务栏状态是否已改变"
					}
					p.refresh()
				})
				return
			}
			if button(key.Key("stop"), "正常退出", buttonToolbar).Outline().Clicked() {
				p.run("正常退出", func(done func(error)) { row.Stop(false, done) })
			} else if button(key.Key("force"), "强制结束", buttonToolbar).DestructiveOutline().Clicked() {
				// AskBeforeKill 由装配层随视图下发：nil 或真 → 现有确认闸；假 → 如实直接执行。
				if p.view.AskKill == nil || p.view.AskKill() {
					p.confirm = idx + 1
				} else {
					p.run("强制结束", func(done func(error)) { row.Stop(true, done) })
				}
			}
		})
		if p.busy {
			return
		}
	}
}

// rowInstance pairs the presence snapshot's instance info with a loader row:
// both cmd scans enumerate the same engine list in order, so equal counts mean
// the same instances. A mismatch is a stale snapshot — fall back to the row's
// own complete label instead of pairing wrong.
func (p *ProcessPanel) rowInstance(idx int) (InstanceStatus, bool) {
	if len(p.view.Rows) == len(p.instances) && idx < len(p.instances) {
		return p.instances[idx], true
	}
	return InstanceStatus{}, false
}
