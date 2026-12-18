package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	gx "guixu/internal/ui"

	"guixu/internal/spec"
)

func releaseState(r releaseRow) string {
	if r.protocol == "TCP" {
		states := [...]string{"未知", "CLOSED", "LISTEN", "SYN-SENT", "SYN-RECEIVED", "ESTABLISHED", "FIN-WAIT-1", "FIN-WAIT-2", "CLOSE-WAIT", "CLOSING", "LAST-ACK", "TIME-WAIT", "DELETE-TCB"}
		if r.state < uint32(len(states)) {
			return states[r.state]
		}
		return "未知"
	}
	return "已绑定"
}

func releaseDescription(r releaseRow) string {
	return fmt.Sprintf("%s   %s   %s   PID %d", r.protocol, r.local, releaseState(r), r.pid)
}

func releaseProcess(r releaseRow) string {
	if r.id.Path == "" {
		return "—"
	}
	return filepath.Base(r.id.Path)
}

func releaseStarted(r releaseRow) string {
	// FILETIME stores 100 ns ticks since 1601. Convert before multiplying
	// to avoid wrapping malformed values into plausible modern dates.
	ticks := r.id.Created
	const epoch = 116444736000000000
	if ticks <= epoch {
		return "未获取"
	}
	t := time.Unix(int64((ticks-epoch)/10000000), int64((ticks-epoch)%10000000)*100)
	if t.After(time.Now()) {
		return "未获取"
	}
	return t.Local().Format("2006-01-02 15:04")
}

// releaseKills 判定该记录能否走「结束进程」闸——与 action() 画「只读」还是画按钮同口径。
func releaseKills(r releaseRow) bool { return r.denied == "" }

// sortReleasableFirst 把可结束的进程排到列表最前，只读记录压后；组内保持原有端口序。
func sortReleasableFirst(rows []releaseRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		return releaseKills(rows[i]) && !releaseKills(rows[j])
	})
}

// releaseCounts 是端口查询结果的分类计数（本页口径）。
type releaseCounts struct {
	total, free, readOnly, listen, active int
}

// countRelease 统计：可释放 / 只读 / 监听（TCP LISTEN 与 UDP 已绑定）/ 使用中（其余 TCP 连接态）。
func countRelease(rows []releaseRow) releaseCounts {
	var s releaseCounts
	for _, r := range rows {
		s.total++
		if releaseKills(r) {
			s.free++
		} else {
			s.readOnly++
		}
		if r.protocol == "UDP" || r.state == 2 {
			s.listen++
		} else {
			s.active++
		}
	}
	return s
}

// quickPorts 与 旧实现PortKillView QUICK_PORTS 同档：常用开发端口一键查。
var quickPorts = [...]string{"80", "443", "3000", "5173", "8080", "8000", "3306", "6379", "27017"}

func newPortReleaseView(inv *app.Invalidator, askKill func() bool) func(ui.C) {
	return portReleaseView(inv, releaseQuery, askKill)
}

// portReleaseView 画释放端口页。askKill 读「结束进程前先确认」偏好（装配层
// 注入，与设置页共享同一枚 prefs）：nil 或返回真 = 保留二次确认闸（默认，安全档）；
// 返回假 = 点击直接执行，结果仍由 run 的状态话术如实报（不装作没发生）。
func portReleaseView(inv *app.Invalidator, query func(uint16) ([]releaseRow, error), askKill func() bool) func(ui.C) {
	input, status := "", ""
	var port uint16
	var rows []releaseRow
	var pending *releaseRow
	var expires time.Time
	var recent []uint16
	type result struct {
		rows   []releaseRow
		status string
	}
	done := make(chan result, 1)
	busy, started := false, false
	run := func(p uint16, target *releaseRow) {
		if busy {
			return
		}
		port, busy, pending, rows = p, true, nil, nil
		status = "正在读取端口表…"
		if p != 0 {
			for i, q := range recent {
				if p == q {
					recent = append(recent[:i], recent[i+1:]...)
					break
				}
			}
			recent = append(recent, p)
			if len(recent) > 5 {
				recent = recent[1:]
			}
		}
		go func() {
			msg := ""
			if target != nil {
				if err := releaseConfirmed(*target); err != nil {
					msg = "未终止：" + err.Error()
				} else {
					msg = "已发送终止请求。"
				}
			}
			r, err := query(p)
			if err != nil {
				msg += " 读取失败：" + err.Error()
			} else {
				sortReleasableFirst(r) // 能结束的排最前，只读压后
				msg += fmt.Sprintf(" 共 %d 条", len(r))
			}
			done <- result{rows: r, status: strings.TrimSpace(msg)}
			inv.Invalidate()
		}()
	}
	return func(c ui.C) {
		if !started {
			started = true
			run(0, nil)
		}
		select {
		case r := <-done:
			rows, status, busy = r.rows, r.status, false
		default:
		}
		wide := c.Bounds().Width >= 740
		action := func(k ui.C, r releaseRow, detail bool) {
			if r.denied != "" {
				if detail {
					ui.Wrap(k, "只读 · "+r.denied).Muted()
				} else {
					ui.Text(k, "只读").FontSize(12).Muted().Background(c.Theme().Muted).PadX(8).PadY(2).Radius(6)
				}
			} else if ui.Button(k.Key("release"), "结束进程…").DestructiveOutline().Small().Disabled(busy).Clicked() {
				if askKill == nil || askKill() {
					pending, expires = &r, time.Now().Add(2*time.Minute)
				} else {
					run(port, &r) // 机主已勾「不再询问」：跳过确认闸直接执行，结果照实回写 status
				}
			}
		}
		// 页头/滚动区与托管页共用同一份外壳；功能页没有远程版本，Tabs 缺席即不画标签。
		shell := gx.PageShell{
			ID:      spec.FeaturePortKill,
			Kind:    "网络工具",
			Title:   "释放端口",
			Summary: "先查询本机端口。只有可操作的进程才能在二次确认后结束。",
			Scroll:  func(string) string { return "滚动端口列表" },
		}
		shell.View(c, func(string) {
			if pending != nil {
				r := *pending
				ui.Wrap(c, "确认终止进程并释放端口？").Bold().Color(c.Theme().Danger)
				ui.Wrap(c, releaseDescription(r))
				ui.Wrap(c, r.id.Path)
				ui.Wrap(c, "启动时间："+releaseStarted(r))
				ui.Wrap(c, "将强制结束整个进程，而非仅关闭此端口。未保存的数据可能丢失。").Bold()
				if ui.Button(c.Key("cancel-release"), "取消").Clicked() {
					pending = nil
				}
				if ui.Button(c.Key("confirm-release"), "确认终止").DestructiveOutline().Clicked() {
					if time.Now().After(expires) {
						pending = nil
						status = "确认已过期，请重新选择。"
					} else {
						run(port, &r)
					}
				}
				return
			}
			if askKill != nil && !askKill() {
				// 如实报：确认闸被机主自己的偏好关掉，页面上要说得出来。
				ui.Wrap(c, "已按设置跳过终止确认：点击「结束进程…」将直接结束该进程，结果照实报告。").Color(c.Theme().Danger)
			}
			gx.SectionCard(c, "查询本机端口", func() {
				field := ui.Column(c.Key("input-box"))
				if wide {
					field = field.Grow(1)
				} else {
					field = field.FillWidth()
				}
				field.Children(func() {
					ui.TextField(c.Key("port"), &input, "端口号", "输入端口号（1–65535）")
				})
				ui.Flow(c.Key("query-actions")).Gap(6).Children(func() {
					if ui.Button(c.Key("query-port"), "查询端口").Disabled(busy).Clicked() {
						n, err := strconv.ParseUint(strings.TrimSpace(input), 10, 16)
						if err != nil || n == 0 {
							status = "请输入 1 至 65535 的端口号"
						} else {
							run(uint16(n), nil)
						}
					}
					if ui.Button(c.Key("listeners"), "查看全部监听").Outline().Disabled(busy).Clicked() {
						run(0, nil)
					}
				})
			})
			ui.Flow(c.Key("quick-ports")).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				ui.Text(c, "常用开发端口:").Muted()
				for _, q := range quickPorts {
					b := ui.Button(c.Key("quick-"+q), ":"+q).Small().Disabled(busy)
					if input != q {
						b = b.Outline()
					}
					if b.Clicked() {
						input = q
						if n, err := strconv.ParseUint(q, 10, 16); err == nil && n > 0 {
							run(uint16(n), nil)
						}
					}
				}
			})
			if len(recent) > 0 {
				ui.Flow(c.Key("recent-ports")).Gap(6).Items(ui.Center).Children(func() {
					ui.Text(c, "本次查询").Muted()
					for i := len(recent) - 1; i >= 0; i-- {
						q := recent[i]
						if ui.Button(c.KeyInt(int(q)), fmt.Sprintf(":%d", q)).Ghost().Small().Disabled(busy).Clicked() {
							input = fmt.Sprint(q)
							run(q, nil)
							break
						}
					}
				})
			}
			title := "当前活跃监听端口"
			if port != 0 {
				title = fmt.Sprintf("端口 :%d 占用详情", port)
			}
			gx.SectionCard(c, title+" · "+status, func() {
				if len(rows) == 0 {
					if !busy && strings.HasSuffix(status, "共 0 条") {
						ui.Wrap(c, "此次查询未发现匹配的 TCP / UDP 记录。").Muted()
					}
					return
				}
				st := countRelease(rows)
				ui.Flow(c.Key("port-stats")).FillWidth().Gap(10).Items(ui.Center).PadY(4).Children(func() {
					ui.Text(c, fmt.Sprintf("可释放 %d", st.free)).Bold().Color(c.Theme().Primary)
					ui.Text(c, fmt.Sprintf("只读 %d", st.readOnly)).Muted()
					ui.Text(c, fmt.Sprintf("监听 %d", st.listen))
					if st.active > 0 {
						ui.Text(c, fmt.Sprintf("使用中 %d", st.active))
					}
				})
				if wide {
					ui.Row(c.Key("port-head")).FillWidth().Gap(10).Pad(8).Background(c.Theme().Muted).Children(func() {
						ui.Text(c, "协议").Width(44).Muted()
						ui.Text(c, "绑定地址 / 状态").Width(190).Muted()
						ui.Text(c, "进程 / 路径").Grow(1).Muted()
						ui.Text(c, "PID / 启动时间").Width(136).Muted()
						ui.Text(c, "操作").Width(96).Muted()
					})
				}
				for item := range rows {
					r := rows[item]
					k := c.KeyInt(item)
					path := r.id.Path
					if path == "" {
						path = "路径未获取"
					}
					copyPath := func() {
						if port != 0 && r.id.Path != "" && ui.Button(k.Key("copy"), "复制路径").Small().Ghost().Clicked() {
							if err := ui.SetClipboardText(r.id.Path); err != nil {
								status = "复制失败：" + err.Error()
							} else {
								status = "路径已复制"
							}
						}
					}
					if wide {
						ui.Row(k).FillWidth().Gap(10).Pad(8).Items(ui.Center).Background(c.Theme().Card).Children(func() {
							ui.Text(k, r.protocol).Width(44).Bold()
							ui.Column(k).Width(190).Children(func() {
								ui.Text(k, r.local.String()).Mono().Ellipsis()
								ui.Text(k, releaseState(r)).FontSize(12).Muted()
							})
							ui.Column(k).Grow(1).Children(func() {
								ui.Text(k, releaseProcess(r)).Bold().Ellipsis()
								if port == 0 {
									ui.Text(k, path).FontSize(12).Muted().Ellipsis()
								} else {
									ui.Wrap(k, path).FontSize(12).Muted()
									copyPath()
								}
							})
							ui.Column(k).Width(136).Children(func() {
								ui.Text(k, fmt.Sprint(r.pid)).Mono()
								ui.Text(k, releaseStarted(r)).FontSize(12).Muted()
							})
							ui.Column(k).Width(96).Children(func() { action(k, r, port != 0) })
						})
						continue
					}
					ui.Column(k).FillWidth().Pad(10).Radius(8).Gap(4).Background(c.Theme().Card).Border(1, c.Theme().Border).Children(func() {
						ui.Wrap(k, releaseDescription(r)).Bold()
						ui.Wrap(k, releaseProcess(r)+" · 启动时间："+releaseStarted(r))
						ui.Wrap(k, path).FontSize(12).Muted()
						copyPath()
						action(k, r, port != 0)
					})
				}
			})
		})
	}
}
