package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	vivaui "github.com/vivaui/viva/ui"
	"guixu/internal/dataroot"
	"guixu/internal/platform/windows/lanneighbor"
	gx "guixu/internal/ui"

	"guixu/internal/spec"
)

type lanLink struct {
	name   string
	luid   uint64
	local  netip.Addr
	subnet netip.Prefix
}

// Limit even a large directly attached subnet to the local address's /24.
func lanSubnet(ip netip.Addr, bits int) (netip.Prefix, bool) {
	if !ip.Is4() || !ip.IsPrivate() || bits < 0 || bits > 31 {
		return netip.Prefix{}, false
	}
	return netip.PrefixFrom(ip, max(24, bits)).Masked(), true
}

func lanLinks() ([]lanLink, error) {
	addrs, err := lanneighbor.Addresses()
	if err != nil {
		return nil, err
	}
	var links []lanLink
	for _, a := range addrs {
		if p, ok := lanSubnet(a.IP, a.Bits); ok {
			links = append(links, lanLink{a.Name, a.LUID, a.IP, p})
		}
	}
	return links, nil
}

func (l lanLink) targets() []netip.Addr {
	var ips []netip.Addr
	for ip := l.subnet.Addr(); l.subnet.Contains(ip); ip = ip.Next() {
		if ip == l.local {
			continue
		}
		if l.subnet.Bits() < 31 && (ip == l.subnet.Addr() || !l.subnet.Contains(ip.Next())) {
			continue
		}
		ips = append(ips, ip)
	}
	return ips
}

type lanResult struct {
	ip      netip.Addr
	mac     string
	link    string
	elapsed time.Duration
}

func lanARP(l lanLink, ip netip.Addr) lanResult {
	start := time.Now()
	mac := lanneighbor.MAC(l.luid, ip)
	return lanResult{ip: ip, mac: mac, link: l.name, elapsed: time.Since(start)}
}

// A probe blocks inside ResolveIpNetEntry2 until the device answers or the
// stack gives up, so the wall clock of a sweep is set by how many lookups run at
// once, not by how fast the network is: measured on a live /24, eight probes in
// flight cleared 126 addresses in 41 s (3 addresses/s) while 64 cleared them in
// 6 s (20 addresses/s) - a full range now lands in about 13 s instead of over a
// minute. lanProbeWorkers keeps that a bounded burst of the same read-only
// neighbour lookups rather than one lookup per address with no limit.
const (
	lanProbeWorkers = 64
	lanScanTimeout  = 90 * time.Second
)

// lanProbeOrder lists the addresses to check, likeliest device first: the
// customary gateway, then the neighbours closest to this host, then the rest in
// address order. Discovery then fills its list in the opening seconds instead of
// waiting on whichever slice of the range happens to answer.
func lanProbeOrder(local netip.Addr, targets []netip.Addr) []netip.Addr {
	nearest := int(local.As4()[3])
	rank := func(ip netip.Addr) int {
		last := int(ip.As4()[3])
		switch {
		case last == 1:
			return -1
		case last > nearest:
			return last - nearest
		default:
			return nearest - last
		}
	}
	order := slices.Clone(targets)
	slices.SortFunc(order, func(a, b netip.Addr) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), a.Compare(b))
	})
	return order
}

func lanRun(ctx context.Context, l lanLink, targets []netip.Addr, probe func(lanLink, netip.Addr) lanResult, emit func(lanResult)) {
	var wg sync.WaitGroup
	jobs := make(chan netip.Addr)
	for range min(lanProbeWorkers, len(targets)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ip := range jobs {
				if ctx.Err() != nil {
					return
				}
				r := probe(l, ip)
				if r.link == "" {
					r.link = l.name
				}
				emit(r)
			}
		}()
	}
dispatch:
	for _, ip := range targets {
		select {
		case jobs <- ip:
		case <-ctx.Done():
			break dispatch
		}
	}
	close(jobs)
	wg.Wait()
}

// lanProgress is the tally a running discovery shares with the window thread: an
// address counted and a device listed the moment its probe returns, so the view
// reads "已扫描 N 个地址 / 已发现 M 台" live instead of after the last probe.
// Workers only touch it under mu; the view folds it in on the window thread, so a
// dropped wake costs one frame at most and can never lose a result.
type lanProgress struct {
	mu       sync.Mutex
	scanned  int
	arrivals []lanResult
	finished bool
	status   string
}

func (p *lanProgress) publish(r lanResult) {
	p.mu.Lock()
	p.scanned++
	if r.mac != "" {
		p.arrivals = append(p.arrivals, r)
	}
	p.mu.Unlock()
}

func (p *lanProgress) finish(status string) {
	p.mu.Lock()
	p.finished, p.status = true, status
	p.mu.Unlock()
}

// take returns the running tally plus the devices not yet folded into the view.
func (p *lanProgress) take() (scanned int, arrivals []lanResult, finished bool, status string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	scanned, arrivals, finished, status = p.scanned, p.arrivals, p.finished, p.status
	p.arrivals = nil
	return
}

func lanRunStatus(err error) string {
	switch err {
	case context.Canceled:
		return "已停止"
	case context.DeadlineExceeded:
		return "时间上限已到"
	}
	return "发现完成"
}

func lanRemarkPath(mac string) string {
	return filepath.Join(dataroot.StateDir(), "lan-remarks", strings.ReplaceAll(mac, ":", "")+".txt")
}
func saveLANRemark(mac, value string) error {
	path := lanRemarkPath(mac)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".remark-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(value)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}

func newLANView(inv *vivaapp.Invalidator) func(vivaui.C) {
	return lanView(inv, lanLinks)
}

// Keep results only when the exact adapter and address still exist, even if
// Windows returns the interfaces in a different order.
func lanRefreshedSelection(current []lanLink, previous lanLink) (index int, keepResults bool) {
	if i := slices.Index(current, previous); i >= 0 {
		return i, true
	}
	return 0, false
}

func lanView(inv *vivaapp.Invalidator, list func() ([]lanLink, error)) func(vivaui.C) {
	return lanProbeView(inv, list, lanARP)
}

func lanProbeView(inv *vivaapp.Invalidator, list func() ([]lanLink, error), probe func(lanLink, netip.Addr) lanResult) func(vivaui.C) {
	var editing, draft string
	var choice lanLink
	var links []lanLink
	var selected, scanned, total int
	var rows []lanResult
	notes := map[string]*string{}
	var live *lanProgress
	var ctx context.Context
	var stop context.CancelFunc
	var loaded bool
	var notice string
	var status string
	var lastScan string
	var feedbackIP netip.Addr
	var feedback string
	clearScan := func() {
		rows = nil
		scanned, total = 0, 0
		status, lastScan = "", ""
		feedbackIP, feedback = netip.Addr{}, ""
	}
	// merge folds into the view everything the workers published since the last
	// frame. It runs on the window thread only: posted by the scan for a live
	// repaint, and replayed at the top of every frame as the backstop.
	merge := func() {
		p := live
		if p == nil {
			return
		}
		n, arrivals, finished, last := p.take()
		scanned = n
		for _, r := range arrivals {
			if notes[r.mac] == nil {
				b, err := os.ReadFile(lanRemarkPath(r.mac))
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					notice = "读取备注失败：" + err.Error()
				}
				s := string(b)
				notes[r.mac] = &s
			}
			i, _ := slices.BinarySearchFunc(rows, r, func(a, b lanResult) int { return a.ip.Compare(b.ip) })
			rows = slices.Insert(rows, i, r)
		}
		if finished {
			status, live, stop = last, nil, nil
		}
	}
	// wake asks the window to run merge and repaint. A post the window refuses
	// (closed, or already behind) still reaches a frame through Invalidate.
	wake := func() {
		if !inv.Post(merge) {
			inv.Invalidate()
		}
	}
	refresh := func() {
		var previous lanLink
		if len(links) > 0 {
			previous = links[selected]
		}
		var err error
		links, err = list()
		if err != nil {
			links = nil
		}
		var keep bool
		selected, keep = lanRefreshedSelection(links, previous)
		if !keep {
			clearScan()
		}
		if err != nil {
			notice = "读取网卡失败：" + err.Error()
		} else if len(links) == 0 {
			notice = "没有可用的直连私网 IPv4 网卡。"
		} else {
			notice = ""
		}
	}
	return func(c vivaui.C) {
		if !loaded {
			refresh()
			loaded = true
		}
		merge()
		remarkField := func(k vivaui.C, r lanResult) {
			if editing == r.mac {
				vivaui.TextField(k.Key("remark"), &draft, "设备备注", "按 MAC 保存").Grow(1)
				return
			}
			label := *notes[r.mac]
			if label == "" {
				label = "+ 添加备注"
			}
			if vivaui.Button(k.Key("edit"), label).Ghost().Small().Grow(1).Ellipsis().Clicked() {
				editing, draft = r.mac, *notes[r.mac]
			}
		}
		lanDeviceActions := func(k vivaui.C, r lanResult) {
			if editing == r.mac && vivaui.Button(k.Key("save"), "保存备注").Small().Clicked() {
				feedbackIP = r.ip
				if err := saveLANRemark(r.mac, draft); err != nil {
					feedback = "保存失败：" + err.Error()
				} else {
					feedback = "备注已保存"
					*notes[r.mac], editing = draft, ""
				}
			}
			if editing == r.mac && vivaui.Button(k.Key("cancel"), "取消").Ghost().Small().Clicked() {
				editing = ""
			}
			if editing == r.mac {
				return
			}
			copyValue := func(key, label, value string) {
				if vivaui.Button(k.Key(key), label).Outline().Small().Clicked() {
					feedbackIP = r.ip
					if err := vivaui.SetClipboardText(value); err != nil {
						feedback = "复制失败：" + err.Error()
					} else {
						feedback = "已复制 " + value
					}
				}
			}
			copyValue("copy", "复制 IP", r.ip.String())
			copyValue("copy-mac", "复制 MAC", r.mac)
		}
		shell := gx.PageShell{
			ID:      spec.FeatureLan,
			Kind:    "网络工具",
			Title:   "局域网设备发现",
			Summary: "查看当前网络中有响应的设备，按 IP 或 MAC 识别并添加备注。",
			Scroll:  func(string) string { return "滚动设备列表" },
		}
		shell.View(c, func(string) {
			gx.SectionCard(c, "发现范围", func() {
				if len(links) == 0 {
					vivaui.Text(c, "无可用网卡").Bold()
				} else {
					vivaui.Text(c, "已选网卡").Bold().Color(c.Theme().Primary)
					l := links[selected]
					if len(links) > 1 {
						choice = l
						vivaui.Select(c.Key("lan-adapter"), &choice, links, func(v lanLink) string { return v.name + " · " + v.local.String() }).Width(min(360, c.Bounds().Width-24)).Disabled(stop != nil)
						if choice != l {
							selected = slices.Index(links, choice)
							clearScan()
							editing = ""
							notice = ""
							l = choice
						}
					} else {
						vivaui.Wrap(c, l.name).Bold()
					}
					vivaui.Flow(c).FillWidth().Gap(8).Children(func() {
						vivaui.Text(c, "网段 "+l.subnet.String()).Mono()
						vivaui.Text(c, "本机 "+l.local.String()).Mono()
					})
				}
				vivaui.Flow(c).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
					if vivaui.Button(c.Key("lan-refresh"), "刷新网卡").Outline().Disabled(stop != nil).Clicked() {
						refresh()
					}
					if stop == nil && vivaui.Button(c.Key("lan-start"), "开始发现").Disabled(len(links) == 0).Clicked() {
						l := links[selected]
						current, err := list()
						valid := false
						for _, item := range current {
							if item == l {
								valid = true
								break
							}
						}
						if err != nil {
							notice = err.Error()
						} else if !valid {
							refresh()
							notice = "网卡已变化，请重新选择。"
						} else {
							targets := lanProbeOrder(l.local, l.targets())
							scanned, total = 0, len(targets)
							rows, feedback = nil, ""
							lastScan = l.name + " · " + l.subnet.String()
							feedbackIP = netip.Addr{}
							status = "正在发现"
							notice = ""
							ctx, stop = context.WithTimeout(context.Background(), lanScanTimeout)
							p := &lanProgress{}
							live = p
							go func(run context.Context, cancel context.CancelFunc, p *lanProgress) {
								defer cancel()
								lanRun(run, l, targets, probe, p.publish)
								p.finish(lanRunStatus(run.Err()))
								wake()
							}(ctx, stop, p)
						}
					}
					if stop != nil && vivaui.Button(c.Key("lan-stop"), "停止发现").Outline().Disabled(ctx.Err() != nil).Clicked() {
						stop()
						status = "正在停止"
					}
				})
			})
			if notice != "" {
				vivaui.Wrap(c, notice)
			}
			if status != "" {
				gx.SectionCard(c, "发现进度", func() {
					vivaui.Wrap(c, lastScan).Muted()
					vivaui.Row(c).FillWidth().Items(vivaui.Center).Children(func() {
						vivaui.Text(c, fmt.Sprintf("%s · 已扫描 %d / %d 个地址", status, min(scanned, total), total)).Grow(1)
						vivaui.Text(c, fmt.Sprintf("已发现 %d 台", len(rows))).Bold().Color(c.Theme().Primary)
					})
					if total > 0 {
						vivaui.Progress(c, float32(min(scanned, total))/float32(total)).Label("发现进度").FillWidth()
					}
					if live != nil {
						vivaui.Wrap(c, "每有一个地址返回就刷新计数与列表，可随时停止。").Muted().FontSize(12)
					}
				})
			}
			resultsTitle := "发现结果"
			if live != nil {
				resultsTitle = fmt.Sprintf("发现结果 · 已列出 %d 台", len(rows))
			}
			gx.SectionCard(c, resultsTitle, func() {
				if len(rows) == 0 {
					switch {
					case status == "" && len(links) == 0:
						networkEmptyPanel(c, "等待可用网卡", "连接到本地网络后，点击「刷新网卡」。")
					case status == "":
						networkEmptyPanel(c, "尚未开始发现", "选择网卡并开始发现后，响应设备将列在这里。")
					case stop != nil:
						networkEmptyPanel(c, "正在等待设备响应", "发现仍在进行，每有设备响应就即时列在这里。")
					case scanned < total:
						networkEmptyPanel(c, "本轮未收到响应", "已检查的地址均未响应，其余地址未检查。")
					default:
						networkEmptyPanel(c, "未发现响应设备", "请确认设备与所选网卡在同一网段。未响应不代表设备离线。")
					}
					return
				}
				lanRow := func(r lanResult) {
					k := c.Key(r.ip.String())
					ms := r.elapsed.Milliseconds()
					rttBg, rttFg := c.Theme().Hover, c.Theme().MutedForeground
					switch {
					case ms < 20:
						rttFg = c.Theme().Success
						rttBg = rttFg.WithAlpha(0.10).Over(c.Theme().Card)
					case ms < 500:
						rttFg = c.Theme().WarningColor()
						rttBg = rttFg.WithAlpha(0.10).Over(c.Theme().Card)
					}
					if c.Bounds().Width >= 860 {
						row := vivaui.Row(k).FillWidth().Gap(10).Items(vivaui.Center).Pad(10)
						row.Children(func() {
							vivaui.Text(k, r.ip.String()).Width(128).Mono().Bold()
							vivaui.Text(k, r.mac).Width(152).Mono().Ellipsis().Muted()
							vivaui.Text(k, r.link).Width(104).Ellipsis().Muted()
							vivaui.Text(k, fmt.Sprintf("%d ms", ms)).Width(76).FontSize(11).Weight(vivaui.WeightMedium).Color(rttFg).Background(rttBg).PadX(6).PadY(2).Radius(4)
							remarkField(k, r)
							vivaui.Row(k.Key("actions")).Width(216).Gap(6).Items(vivaui.Center).Children(func() {
								lanDeviceActions(k, r)
							})
						})
						return
					}
					vivaui.Column(k).FillWidth().Pad(12).Radius(8).Gap(6).Background(c.Theme().Card).Border(1, c.Theme().Border).Shadow(vivaui.ShadowXS).Children(func() {
						vivaui.Wrap(k, r.ip.String()).Bold()
						vivaui.Wrap(k, fmt.Sprintf("MAC：%s · 网卡：%s", r.mac, r.link)).Muted()
						vivaui.Wrap(k, fmt.Sprintf("响应耗时 %s", r.elapsed.Round(time.Microsecond))).Muted()
						remarkField(k, r)
						vivaui.Flow(k).FillWidth().Gap(8).Children(func() {
							lanDeviceActions(k, r)
						})
						if feedbackIP == r.ip {
							vivaui.Wrap(k, feedback).Muted()
						}
					})
				}
				if c.Bounds().Width >= 860 {
					vivaui.Row(c.Key("lan-head")).FillWidth().Gap(10).Items(vivaui.Center).Pad(10).Background(c.Theme().Muted).Radius(8).Children(func() {
						vivaui.Text(c, "IP 地址").Width(128).Muted().Bold()
						vivaui.Text(c, "MAC 物理地址").Width(152).Muted().Bold()
						vivaui.Text(c, "网卡").Width(104).Muted().Bold()
						vivaui.Text(c, "耗时").Width(76).Muted().Bold()
						vivaui.Text(c, "备注").Grow(1).Muted().Bold()
						vivaui.Text(c, "操作").Width(216).Muted().Bold()
					})
				}
				for i, r := range rows {
					if i > 0 && c.Bounds().Width >= 860 {
						vivaui.Divider(c).Color(c.Theme().Border)
					}
					lanRow(r)
				}
				if feedbackIP.IsValid() && c.Bounds().Width >= 860 && feedback != "" {
					vivaui.Wrap(c, feedback).Muted()
				}
			})
		})
	}
}
