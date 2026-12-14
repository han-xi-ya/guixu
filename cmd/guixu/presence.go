package main

import (
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/vivaui/viva/app"
	"guixu/internal/engine"
	"guixu/internal/spec"
	"guixu/internal/ui"
)

// One worker owns the scan; slow probes cannot overlap the next refresh.
//
// 每轮只抓**一份**进程快照、只读**一遍**账本（engine.PresencePass）：
// 早先逐家调 Presence，一家一份全机进程表 + 一次账本解析，
// 50+ 家 × 每 5 秒一轮 = 界面进程九成的分配量都花在这上面。
// 窗口睡着（最小化/藏托盘）时在场扫描降频：5s→30s。
// 不停摆是故意的——托盘菜单与再显示时数据要基本新鲜；但没必要为
// 没人看的界面每 5 秒把系统交还的内存页重新拽回来（工作集回升的主源）。
var (
	winMinimized atomic.Bool
	winHidden    atomic.Bool
)

func windowAsleep() bool { return winMinimized.Load() || winHidden.Load() }

func presencePace() time.Duration {
	if windowAsleep() {
		return 30 * time.Second
	}
	return 5 * time.Second
}

func watchPresence(m *ui.Model, inv *app.Invalidator) func() {
	stop := make(chan struct{})
	// 加急口：状态类动作落定后由 UI 侧喊一声，立刻重扫一轮（缓冲 1，多次请求合并），
	// 顶部在场彽标不必等 5 秒节拍。动作后仍按实测报，不拿"动作已投递"折成"已生效"。
	recheck := make(chan struct{}, 1)
	m.SetPresenceRecheck(func(string) {
		select {
		case recheck <- struct{}{}:
		default:
		}
	})
	go func() {
		all := spec.All()
		p := engine.LocalProcess{}
		var previous map[string]string
		var previousRunning map[string][]ui.InstanceStatus
		for {
			pass, perr := p.BeginPresence()
			labels := make(map[string]string, len(all))
			running := make(map[string][]ui.InstanceStatus)
			for _, s := range all {
				select {
				case <-stop:
					return
				default:
				}
				// 快照抓不到就**每家都记成"读取失败"**，不许拿上一轮的数充数（红线 A2）。
				state, err := engine.ProcessPresence{}, perr
				if perr == nil {
					state, err = pass.Presence(s.ID)
				}
				labels[s.ID] = presenceSummary(state, err)
				if err == nil && len(state.Instances) != 0 {
					running[s.ID] = instanceStatuses(state, time.Now())
				}
			}
			if !maps.Equal(previous, labels) || !maps.EqualFunc(previousRunning, running, slices.Equal[[]ui.InstanceStatus]) {
				inv.Post(func() {
					m.SetPresence(labels)
					m.SetRunningInstances(running)
				})
				previous, previousRunning = labels, running
			}
			select {
			case <-stop:
				return
			case <-recheck:
				// 动作落定后的加急重扫：不等 5 秒节拍，立刻按实测回写彽标。
			case <-time.After(presencePace()):
			}
		}
	}()
	return func() { close(stop) }
}

func instanceStatuses(state engine.ProcessPresence, now time.Time) []ui.InstanceStatus {
	rows := make([]ui.InstanceStatus, 0, len(state.Instances))
	for _, i := range state.Instances {
		rows = append(rows, ui.InstanceStatus{
			PID: i.Process.PID, StartedAt: i.Process.StartedAt, Origin: i.Origin,
			Version: i.Version, Uptime: engine.UptimeText(i.Process.StartedAt, now),
		})
	}
	return rows
}

func presenceSummary(state engine.ProcessPresence, err error) string {
	if err != nil {
		return "运行状态读取失败"
	}
	if len(state.Instances) == 0 {
		return "未运行"
	}
	var current, other, external, unknown bool
	for _, i := range state.Instances {
		switch i.Origin {
		case "本地":
			if i.Current {
				current = true
			} else {
				other = true
			}
		case "外部":
			external = true
		default:
			unknown = true
		}
	}
	var parts []string
	// 精简：本机在跑就一句"运行中"，别把"当前版/其他本地版"这种没意义的话堆上去。
	if current || other {
		parts = append(parts, "运行中")
	}
	if external {
		parts = append(parts, "外部实例运行")
	}
	if unknown {
		parts = append(parts, "实例来源未核实")
	}
	return strings.Join(parts, " · ")
}
