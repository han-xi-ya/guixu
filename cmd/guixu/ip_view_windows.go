package main

import (
	"context"
	"guixu/internal/artifact"
	"net/http"
	"strconv"
	"strings"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	ui "github.com/vivaui/viva/ui"
	"guixu/internal/spec"
	gx "guixu/internal/ui"
)

type ipAnswer[T any] struct {
	value T
	err   error
}
type ipJob[T any] struct {
	done   chan ipAnswer[T]
	cancel context.CancelFunc
	value  T
	status string
}

func (j *ipJob[T]) start(wake func(), timeout time.Duration, fn func(context.Context) (T, error)) {
	j.startWithResult(wake, timeout, func(ctx context.Context) (T, error) {
		v, err := fn(ctx)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return v, err
	})
}

// restart 让在途或已完成的旧侦查结果作废并重发一次：动作落定后屏上状态
// 只该跟动作后的新实测，动作前抓的旧值（哪怕稍后才回来）不得覆盖回去。
func (j *ipJob[T]) restart(wake func(), timeout time.Duration, fn func(context.Context) (T, error)) {
	if j.done != nil {
		j.cancel()
		j.done = nil
	}
	j.start(wake, timeout, fn)
}

// Mutations may finish their independent registration readback after the
// command deadline. Preserve its result instead of guessing the outcome.
func (j *ipJob[T]) startWithResult(wake func(), timeout time.Duration, fn func(context.Context) (T, error)) {
	if j.done != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	ch := make(chan ipAnswer[T], 1)
	var zero T
	j.value, j.done, j.cancel, j.status = zero, ch, cancel, "正在执行…"
	go func() {
		v, err := fn(ctx)
		cancel()
		ch <- ipAnswer[T]{v, err}
		wake()
	}()
}
func (j *ipJob[T]) poll() {
	select {
	case a := <-j.done:
		j.value, j.done, j.cancel = a.value, nil, nil
		switch {
		case a.err == context.Canceled:
			j.status = "已取消"
		case a.err == context.DeadlineExceeded:
			j.status = "失败：超时"
		case a.err != nil:
			j.status = "失败：" + a.err.Error()
		default:
			j.status = "已完成"
		}
	default:
	}
}

func publicIPClient() *http.Client {
	return &http.Client{Transport: &http.Transport{Proxy: artifact.SystemProxy, DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func newIPView(inv *vivaapp.Invalidator) func(ui.C) {
	client := publicIPClient()
	return ipView(inv, ipAdapters, func(ctx context.Context, v4 bool) (string, error) {
		return ipLookup(ctx, client, v4)
	})
}

func ipView(inv *vivaapp.Invalidator, list func() ([]ipAdapter, error), lookup func(context.Context, bool) (string, error)) func(ui.C) {
	// 三块面板导航交给页头右上角标签：空串 = 默认档（IP 概览），与托管页同一份外壳。
	ipPanels := []string{"IP 概览", "Ping 连通性", "路由追踪"}
	tab := ""
	targets := [2]string{"1.1.1.1", "1.1.1.1"}
	counts := [2]int{4, 20}
	var diag [2]ipJob[string]
	var local ipJob[[]ipAdapter]
	var public [2]ipJob[string]
	feedback := ""
	shown := ""
	loadPublic := func() {
		for i := range public {
			public[i].start(inv.Invalidate, 8*time.Second, func(ctx context.Context) (string, error) { return lookup(ctx, i == 0) })
		}
	}
	startDiag := func(i int) {
		target, n := targets[i], counts[i]
		diag[i].start(inv.Invalidate, 2*time.Minute, func(ctx context.Context) (string, error) { return ipDiagnostic(ctx, i == 1, target, n) })
	}
	loadLocal := func() {
		local.start(inv.Invalidate, 5*time.Second, func(context.Context) ([]ipAdapter, error) { return list() })
	}
	return func(c ui.C) {
		local.poll()
		if local.status == "" {
			loadLocal()
			loadPublic()
		}
		for i := range public {
			public[i].poll()
			diag[i].poll()
		}
		shell := gx.PageShell{
			ID:      spec.FeaturePublicIP,
			Kind:    "网络工具",
			Title:   "IP 查看与网络诊断",
			Summary: "查看公网地址和网卡配置，或诊断到指定目标的网络路径。",
			Tabs:    ipPanels,
			Tab:     &tab,
			Scroll:  func(active string) string { return "滚动 " + active },
		}
		shell.View(c, func(active string) {
			// 换面板即清一次性复制反馈，与旧标签按钮的行为一致。
			if active != shown {
				shown, feedback = active, ""
			}
			copyValue := func(v string) {
				if err := ui.SetClipboardText(v); err != nil {
					feedback = "复制失败：" + err.Error()
				} else {
					feedback = "已复制"
				}
			}
			switch active {
			case ipPanels[0]:
				gx.SectionCard(c, "公网 IP", func() {
					busy := public[0].done != nil || public[1].done != nil
					ui.Flow(c).FillWidth().Gap(8).Children(func() {
						if busy {
							if ui.Button(c, "取消刷新").Clicked() {
								for i := range public {
									if public[i].cancel != nil {
										public[i].cancel()
									}
								}
							}
						} else if ui.Button(c, "刷新公网 IP").Clicked() {
							loadPublic()
						}
					})
					ui.Wrap(c, "显示当前网络的公网出口；使用代理时为代理出口。查询源不可用时会尝试备用源。").Muted()
					for i, title := range []string{"IPv4", "IPv6"} {
						j := &public[i]
						s := j.value
						if s == "" {
							s = j.status
							if s == "" {
								s = "尚未查询"
							}
						}
						ui.Row(c.Key(title)).FillWidth().Items(ui.Center).Gap(6).Children(func() {
							ui.Wrap(c, title+"："+s).Grow(1)
							if j.value != "" && ui.Button(c, "复制").Clicked() {
								copyValue(j.value)
							}
						})
					}
				})
				ui.Flow(c).FillWidth().Gap(8).Children(func() {
					ui.Wrap(c, "活动网卡 · "+local.status).Bold()
					if ui.Button(c, "刷新本机网卡").Disabled(local.done != nil).Clicked() {
						loadLocal()
					}
				})
				if local.status == "已完成" && len(local.value) == 0 {
					ui.Text(c, "没有活动网卡")
				}
				for i, a := range local.value {
					// 网卡名可能重复，卡片键位再按序号隔离。
					gx.SectionCard(c.KeyInt(i), a.name, func() {
						for k, list := range [][]string{a.addresses, a.gateways, a.dns} {
							title := [3]string{"内网地址", "网关", "DNS"}[k]
							if len(list) == 0 {
								ui.Text(c, title+"：无")
							}
							for n, addr := range list {
								ui.Row(c.Key(title + ":" + strconv.Itoa(n))).FillWidth().Items(ui.Center).Gap(6).Children(func() {
									ui.Wrap(c, title+"："+addr).Grow(1)
									if ui.Button(c, "复制").Clicked() {
										copyValue(addr)
									}
									if ui.Button(c, "Ping").Disabled(diag[0].done != nil).Clicked() {
										targets[0] = addr
										tab = ipPanels[1]
										startDiag(0)
									}
								})
							}
						}
					})
				}
			case ipPanels[1], ipPanels[2]:
				i := 0
				if active == ipPanels[2] {
					i = 1
				}
				j := &diag[i]
				ui.TextField(c.Key("target"), &targets[i], "目标 IP / 域名", "例如 1.1.1.1")
				ui.Flow(c.Key("presets")).FillWidth().Gap(4).Children(func() {
					for k, p := range [][2]string{{"阿里 DNS", "223.5.5.5"}, {"腾讯 DNS", "119.29.29.29"}, {"Cloudflare", "1.1.1.1"}, {"Google", "8.8.8.8"}} {
						if i == 1 && k == 1 {
							continue
						}
						if ui.Button(c.KeyInt(k), p[0]).Outline().Clicked() {
							targets[i] = p[1]
						}
					}
				})
				ui.Flow(c.Key("options")).FillWidth().Gap(6).Children(func() {
					label, options := "次数", []int{4, 8, 16}
					if i == 1 {
						label, options = "最大跳数", []int{15, 20, 30}
					}
					ui.Text(c, label)
					for _, n := range options {
						if ui.Button(c.KeyInt(n), strconv.Itoa(n)).Disabled(n == counts[i]).Clicked() {
							counts[i] = n
						}
					}
					if j.done != nil {
						if ui.Button(c, "取消").Clicked() {
							j.cancel()
						}
					} else if ui.Button(c, "开始诊断").Clicked() {
						startDiag(i)
					}
				})
				gx.SectionCard(c, "诊断结果", func() {
					if j.status == "" {
						ui.Wrap(c, "尚未开始诊断").Muted()
					} else {
						ui.Wrap(c, j.status)
					}
					if j.value != "" {
						if ui.Button(c, "复制结果").Clicked() {
							copyValue(j.value)
						}
						for line := range strings.SplitSeq(j.value, "\n") {
							ui.Wrap(c, strings.TrimSuffix(line, "\r"))
						}
					}
				})
			}
			if feedback != "" {
				ui.Wrap(c, feedback)
			}
		})
	}
}
