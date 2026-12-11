package ui

import (
	"fmt"
	"slices"
	"time"

	"github.com/vivaui/viva/ui"
)

type InstanceStatus struct {
	PID                     uint32
	StartedAt               time.Time
	Origin, Version, Uptime string
}

func (m *Model) SetRunningInstances(snapshot map[string][]InstanceStatus) {
	m.running = snapshot
}

func sameInstances(a, b []InstanceStatus) bool {
	return slices.EqualFunc(a, b, func(x, y InstanceStatus) bool {
		return x.PID == y.PID && x.StartedAt.Equal(y.StartedAt) && x.Origin == y.Origin && x.Version == y.Version
	})
}

func (m *Model) instanceStatusRows(c ui.C, id string) {
	for _, r := range m.running[id] {
		k := c.KeyInt(int(r.PID))
		ui.Flow(k).Gap(space8).Items(ui.Center).Children(func() {
			instanceInfoCells(k, r)
		})
	}
}

// instanceInfoCells 画一个运行实例的完整信息（Origin · 版本 + PID + 运行时长）。
// 数值全由装配层算好，界面只摆字。控制台里它是实例行的左半，动作按钮靠右。
func instanceInfoCells(c ui.C, r InstanceStatus) {
	ui.Text(c, r.Origin+" · "+r.Version)
	badge(c, fmt.Sprintf("PID %d", r.PID), badgeNeutral)
	if r.Uptime == "" {
		ui.Text(c, "运行时长未知").Muted()
	} else {
		badge(c, "运行 "+r.Uptime, badgeNeutral)
	}
}

// SetPresence replaces the whole catalog snapshot on the UI thread.
func (m *Model) SetPresence(labels map[string]string) {
	m.presence = labels
}

// SetPresenceRecheck 由装配层注入"立刻重查在场"的触发器（在场 watcher 的加急口）。
// UI 不认识 watcher，只在状态类动作落定后喊一声，让顶部运行状态彽标与进程面板
// 同帧一起实测刷新，不等 watcher 的常规节拍、也不逼机主手点刷新。
func (m *Model) SetPresenceRecheck(fn func(id string)) {
	m.presenceRecheck = fn
}

// requestPresenceRecheck 在 UI 线程请求一次在场重查；未接线（nil）时静默跳过。
func (m *Model) requestPresenceRecheck(id string) {
	if m.presenceRecheck != nil {
		m.presenceRecheck(id)
	}
}

func (m *Model) presenceLabel(id string, registered bool) string {
	if !registered {
		return "运行状态不可查"
	}
	if label := m.presence[id]; label != "" {
		return label
	}
	return "正在查询运行状态"
}

// presenceChip 运行中给绿色高亮徽标（旧实现chip-positive 口径），比黑字"当前版运行中"醒目；
// 其余状态（未运行/查询中/读取失败/不可查）给弱化文字，不抢视觉。
func presenceChip(c ui.C, label string) {
	if isRunning(label) {
		badge(c, label, badgeAccent)
		return
	}
	ui.Text(c, label).Muted()
}
