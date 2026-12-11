package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	vivaui "github.com/vivaui/viva/ui"
	winport "guixu/internal/platform/windows"
	gx "guixu/internal/ui"

	"guixu/internal/spec"
)

// 端口探测页：对单个目标的一组端口做主动 TCP connect 探测。
//
// 这是**真 socket、真出网**的动作（红线 D10）：每个端口发起一次连接、
// 连上即关，不读取也不改动目标状态。页面绝不自发开扫——只有用户填好
// 明确目标并点击「开始探测」后才拨号（无人值守不自动扫外部地址）。
// 超时/并发等默认值单源在平台层（winport），页面只搬运、不另算。

// portScanBudget 一轮探测的墙钟上限：全量 65535 端口在低并发下也能被
// 按时收口，不许无限期挂着一个"正在探测"。
const portScanBudget = 3 * time.Minute

var portScanConcurrencyOptions = [...]string{"10", "30", "100", "300", "500"}

// portScanInputs 把界面输入折成后端事实：单个目标 + 去重升序端口表。
// 任一项不成立就整单报错，不带病开工。
func portScanInputs(rawTarget, rawPorts string) (string, []int, error) {
	target := strings.TrimSpace(rawTarget)
	switch {
	case target == "":
		return "", nil, errors.New("请输入探测目标（单个 IP 或主机名）")
	case strings.ContainsAny(target, " \t/\"'@"):
		return "", nil, fmt.Errorf("目标 %q 不是单个 IP 或主机名", target)
	case strings.Contains(target, ":") && net.ParseIP(target) == nil:
		return "", nil, errors.New("目标不能带端口号，端口请填在端口框")
	}
	ports, err := winport.ParsePorts(rawPorts)
	if err != nil {
		return "", nil, err
	}
	return target, ports, nil
}

func portScanRunStatus(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "已停止"
	case errors.Is(err, context.DeadlineExceeded):
		return "时间上限已到"
	case err != nil:
		return "探测失败：" + err.Error()
	}
	return "探测完成"
}

func portScanServiceLabel(r winport.PortResult) string {
	if r.Service == "" {
		return "未名服务"
	}
	return r.Service
}

// portScanProgress 是探测 worker 与窗口线程之间的活账：每探完一个端口
// 即时入账（与 lanProgress 同形），窗口线程按帧折叠，丢一次唤醒最多晚一帧。
type portScanProgress struct {
	mu       sync.Mutex
	scanned  int
	open     []winport.PortResult
	finished bool
	status   string
}

func (p *portScanProgress) publish(r winport.PortResult) {
	p.mu.Lock()
	p.scanned++
	if r.Status == winport.PortOpen {
		p.open = append(p.open, r)
	}
	p.mu.Unlock()
}

func (p *portScanProgress) finish(status string) {
	p.mu.Lock()
	p.finished, p.status = true, status
	p.mu.Unlock()
}

// take 返回累计进度与尚未折叠上屏的开放端口增量。
func (p *portScanProgress) take() (scanned int, arrivals []winport.PortResult, finished bool, status string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	scanned, arrivals, finished, status = p.scanned, p.open, p.finished, p.status
	p.open = nil
	return
}

func newPortScanView(inv *vivaapp.Invalidator) func(vivaui.C) {
	return portScanView(inv, winport.PortPresets())
}

func portScanView(inv *vivaapp.Invalidator, presets []winport.Preset) func(vivaui.C) {
	target, portsText := "127.0.0.1", "21,22,80,443,1433,3306,3389,5432,6379,8080,8443,9000,27017"
	concurrency, timeoutText := "30", "600"
	var notice, copyMessage, status, lastRun string
	var rows []winport.PortResult
	var scanned, total int
	var live *portScanProgress
	var ctx context.Context
	var cancel context.CancelFunc
	// merge 把 worker 入账的增量折上屏；只在窗口线程跑（Post 投递 + 帧首兜底）。
	merge := func() {
		p := live
		if p == nil {
			return
		}
		n, arrivals, finished, last := p.take()
		scanned = n
		if len(arrivals) > 0 {
			// 定序上屏：并发到达的开放端口按端口号升序，显示与复制同一口径。
			rows = append(rows, arrivals...)
			sort.Slice(rows, func(i, j int) bool { return rows[i].Port < rows[j].Port })
		}
		if finished {
			status, live, cancel = last, nil, nil
		}
	}
	wake := func() {
		if !inv.Post(merge) {
			inv.Invalidate()
		}
	}
	return func(c vivaui.C) {
		merge()
		shell := gx.PageShell{
			ID:      spec.FeaturePortscan,
			Kind:    "网络工具",
			Title:   "端口探测",
			Summary: "对单个目标的多个端口发起 TCP 连接探测，实时列出有响应的端口。",
			Scroll:  func(string) string { return "滚动端口探测结果" },
		}
		shell.View(c, func(string) {
			vivaui.Wrap(c, "主动出网动作：点击「开始探测」后会向目标真实发起 TCP 连接（每端口一次，连上即关）。"+
				"请只对明确的目标使用；本页不会无人值守自动扫描。").Color(c.Theme().WarningColor())
			gx.SectionCard(c, "探测目标", func() {
				vivaui.Column(c).FillWidth().Gap(4).Children(func() {
					vivaui.Text(c, "目标 · IP 或主机名").Bold()
					vivaui.TextField(c.Key("portscan-target"), &target, "目标", "如 192.168.1.1 或 example.com").Disabled(live != nil)
				})
				vivaui.Column(c).FillWidth().Gap(4).Children(func() {
					vivaui.Text(c, "端口 · 支持散点与区间，如 80,443,8000-8010").Bold()
					vivaui.TextField(c.Key("portscan-ports"), &portsText, "端口", "80,443,8000-8010").Disabled(live != nil)
				})
				vivaui.Flow(c.Key("portscan-presets")).FillWidth().Gap(4).Items(vivaui.Center).Children(func() {
					vivaui.Text(c, "常用预设").Muted()
					for _, g := range presets {
						b := vivaui.Button(c.Key("preset-"+g.Name), g.Name).Small().Outline().Disabled(live != nil)
						if b.Clicked() {
							portsText = g.Ports
							notice, copyMessage = "", ""
						}
					}
				})
				vivaui.Wrap(c, "点击预设名即填入端口框："+presetHints(presets, 6)).Muted().FontSize(12)
				vivaui.Flow(c).FillWidth().Gap(10).Items(vivaui.Center).Children(func() {
					vivaui.Column(c).Gap(4).Children(func() {
						vivaui.Text(c, "并发数").Bold()
						vivaui.Select(c.Key("portscan-concurrency"), &concurrency, portScanConcurrencyOptions[:], func(v string) string { return v }).Width(90).Disabled(live != nil)
					})
					vivaui.Column(c).Gap(4).Children(func() {
						vivaui.Text(c, "单端口超时 · 毫秒").Bold()
						vivaui.TextField(c.Key("portscan-timeout"), &timeoutText, "超时", "50–10000").Width(120).Disabled(live != nil)
					})
				})
				vivaui.Flow(c).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
					if live == nil && vivaui.Button(c.Key("portscan-start"), "开始探测").Clicked() {
						copyMessage = ""
						tgt, ports, err := portScanInputs(target, portsText)
						conc, e := strconv.Atoi(strings.TrimSpace(concurrency))
						if e != nil || conc < 1 || conc > winport.PortScanMaxConcurrency {
							err = fmt.Errorf("并发数需为 1 至 %d 的整数", winport.PortScanMaxConcurrency)
						}
						ms, e := strconv.Atoi(strings.TrimSpace(timeoutText))
						if e == nil && (ms < 50 || ms > 10000) {
							err = errors.New("单端口超时需为 50 至 10000 毫秒")
						} else if e != nil && err == nil {
							err = errors.New("单端口超时要填毫秒数")
						}
						if err != nil {
							notice = err.Error()
						} else {
							notice, rows, scanned = "", nil, 0
							total = len(ports)
							lastRun = fmt.Sprintf("%s · %d 个端口", tgt, total)
							status = "正在探测"
							ctx, cancel = context.WithTimeout(context.Background(), portScanBudget)
							p := &portScanProgress{}
							live = p
							go func(run context.Context, stop context.CancelFunc, p *portScanProgress, tgt string, ports []int, conc, ms int) {
								defer stop()
								// Summary 不再另拆字段上屏：账本由 publish 实时累计，
								// 收尾只认 ctx 状态（B4 同口径：不把"未取到"折成成功）。
								winport.Scan(run, tgt, ports, winport.ScanOptions{
									Concurrency: conc,
									Timeout:     time.Duration(ms) * time.Millisecond,
								}, p.publish)
								p.finish(portScanRunStatus(run.Err()))
								wake()
							}(ctx, cancel, p, tgt, ports, conc, ms)
						}
					}
					if live != nil {
						if vivaui.Button(c.Key("portscan-stop"), "停止探测").Outline().Disabled(ctx.Err() != nil).Clicked() {
							cancel()
							status = "正在停止"
						}
					}
				})
				if notice != "" {
					vivaui.Wrap(c, notice).Color(c.Theme().Danger)
				}
			})
			if status != "" {
				gx.SectionCard(c, "探测进度", func() {
					vivaui.Wrap(c, lastRun).Muted()
					vivaui.Row(c).FillWidth().Items(vivaui.Center).Children(func() {
						vivaui.Text(c, fmt.Sprintf("%s · 已探测 %d / %d 个端口", status, min(scanned, total), total)).Grow(1)
						vivaui.Text(c, fmt.Sprintf("开放 %d 个", len(rows))).Bold().Color(c.Theme().Primary)
					})
					if total > 0 {
						vivaui.Progress(c, float32(min(scanned, total))/float32(total)).Label("探测进度").FillWidth()
					}
					if live != nil {
						vivaui.Wrap(c, "每探完一个端口就刷新计数，开放端口即时列出；可随时停止。").Muted().FontSize(12)
					}
				})
			}
			gx.SectionCard(c, fmt.Sprintf("开放端口 · %d", len(rows)), func() {
				vivaui.Wrap(c, "仅列出建立过 TCP 连接的端口；其余端口未开放、被过滤或尚未探完，不逐条列出。").Muted().FontSize(12)
				if len(rows) > 0 && vivaui.Button(c.Key("portscan-copy"), "复制结果").Outline().Small().Clicked() {
					if err := vivaui.SetClipboardText(portScanClipboard(lastRun, rows)); err != nil {
						copyMessage = "复制失败：" + err.Error()
					} else {
						copyMessage = "结果已复制"
					}
				}
				if copyMessage != "" {
					vivaui.Text(c, copyMessage).Muted()
				}
				if len(rows) == 0 {
					switch {
					case status == "":
						networkEmptyPanel(c, "尚未开始探测", "填好目标与端口后点击「开始探测」。")
					case live != nil:
						networkEmptyPanel(c, "正在等待端口响应", "探测仍在进行，有端口响应就即时列在这里。")
					default:
						networkEmptyPanel(c, "本轮未发现开放端口", "目标可能对全部端口拒绝或无响应，也可能是防火墙滤掉了探测包。")
					}
					return
				}
				wide := c.Bounds().Width >= 560
				if wide {
					vivaui.Row(c).FillWidth().Pad(8).Gap(10).Background(c.Theme().Muted).Children(func() {
						vivaui.Text(c, "端口").Width(84).Muted()
						vivaui.Text(c, "状态").Width(72).Muted()
						vivaui.Text(c, "服务").Grow(1).Muted()
						vivaui.Text(c, "耗时").Width(96).Muted()
					})
				}
				for i, r := range rows {
					k := c.KeyInt(i)
					if i > 0 {
						vivaui.Divider(k)
					}
					if wide {
						vivaui.Row(k).FillWidth().Pad(8).Gap(10).Items(vivaui.Center).Children(func() {
							vivaui.Text(k, strconv.Itoa(r.Port)).Mono().Bold().Width(84)
							vivaui.Text(k, "开放").Color(c.Theme().Success).Width(72)
							vivaui.Text(k, portScanServiceLabel(r)).Grow(1)
							vivaui.Text(k, r.Latency.String()).Width(96).Muted()
						})
					} else {
						vivaui.Row(k).FillWidth().Pad(8).Gap(8).Children(func() {
							vivaui.Text(k, strconv.Itoa(r.Port)).Mono().Bold().Grow(1)
							vivaui.Text(k, portScanServiceLabel(r)).Grow(2)
							vivaui.Text(k, "耗时 "+r.Latency.String()).Grow(2).Muted()
						})
					}
				}
			})
		})
	}
}

// presetHints 把预设名与适用场景收成一行提示，避免整页塞满说明文字。
func presetHints(presets []winport.Preset, max int) string {
	var parts []string
	for i, g := range presets {
		if i >= max {
			parts = append(parts, "…")
			break
		}
		parts = append(parts, g.Name)
	}
	return strings.Join(parts, " · ") + "，点击即填入端口框"
}

func portScanClipboard(lastRun string, rows []winport.PortResult) string {
	var b strings.Builder
	b.WriteString("端口探测 · " + lastRun + "\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "%d\t开放\t%s\t%v\n", r.Port, portScanServiceLabel(r), r.Latency)
	}
	return b.String()
}
