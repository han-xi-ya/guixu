package main

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	vivaui "github.com/vivaui/viva/ui"
	gx "guixu/internal/ui"

	"guixu/internal/spec"
)

const networkProbeTimeout = 5 * time.Second

func networkAddress(host, port string) (string, error) {
	host, port = strings.TrimSpace(host), strings.TrimSpace(port)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") && net.ParseIP(host[1:len(host)-1]) != nil {
		host = host[1 : len(host)-1]
	}
	if net.ParseIP(host) == nil {
		for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
			if len(host) > 254 || len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				return "", errors.New("请输入单个 IP 或主机名")
			}
			for _, r := range label {
				if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
					return "", errors.New("请输入单个 IP 或主机名")
				}
			}
		}
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return "", errors.New("请输入 1 至 65535 的单个端口")
	}
	return net.JoinHostPort(host, strconv.FormatUint(n, 10)), nil
}

func checkNetworkTCP(ctx context.Context, address string) error {
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return err
	}
	return conn.Close()
}

func networkProbeStatus(err error) string {
	if err == nil {
		return "成功：已建立 TCP 连接"
	}
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return "超时：未能及时建立 TCP 连接（总时限 5 秒）"
	}
	return "失败：" + err.Error()
}

const networkIdle = -1

var networkTabs = [...]string{"TCP 连通性", "代理连通性"}

// probeOutcome 把一次测试拆成三段：目标、状态话术、耗时——屏面不再拼一整条字符串。
type probeOutcome struct {
	target, status, elapsed string
	readings                []egressReading
}

type networkProbeState struct {
	active  int // owning tab until its completion is consumed
	results [len(networkTabs)]probeOutcome
}

func (s *networkProbeState) start(tab int, target string) {
	s.active = tab
	s.results[tab] = probeOutcome{target: target, status: "正在测试…"}
}

func (s *networkProbeState) finish(o probeOutcome) {
	s.results[s.active] = o
	s.active = networkIdle
}

func (s *networkProbeState) button(tab int) string {
	if s.active == networkIdle {
		return "测试连通性"
	}
	if s.active == tab {
		return "正在测试…"
	}
	return "等待" + networkTabs[s.active] + "测试完成"
}

func newNetworkView(inv *vivaapp.Invalidator) func(vivaui.C) {
	return networkView(inv, proxyReport)
}

func networkView(inv *vivaapp.Invalidator, probe func(context.Context, *url.URL, bool, []string) probeOutcome) func(vivaui.C) {
	host, port := "127.0.0.1", "80"
	kind, proxyHost, proxyPort := "socks5", "127.0.0.1", "7890"
	var username, password, copyMessage string
	var credentials, options, skipTLS bool
	timeoutText := "5000"
	state := networkProbeState{active: networkIdle}
	done := make(chan probeOutcome, 1)
	tabSel := ""
	return func(c vivaui.C) {
		select {
		case r := <-done:
			state.finish(r)
		default:
		}
		shell := gx.PageShell{
			ID:      spec.FeatureNettest,
			Kind:    "网络工具",
			Title:   "网络测试",
			Summary: "对目标做一次 TCP 连通或代理出口验证：只探测可达性，不改动本机与目标的任何配置。",
			Tabs:    networkTabs[:],
			Tab:     &tabSel,
			Scroll:  func(active string) string { return "滚动 " + active },
		}
		shell.View(c, func(active string) {
			tab := 0
			if active == networkTabs[1] {
				tab = 1
			}
			gx.SectionCard(c, []string{"TCP 连接目标", "代理设置"}[tab], func() {
				if tab == 0 {
					wide := c.Bounds().Width >= 640
					var fields vivaui.Box
					if wide {
						fields = vivaui.Row(c)
					} else {
						fields = vivaui.Column(c)
					}
					fields.FillWidth().Gap(8).Children(func() {
						hostBox := vivaui.Column(c)
						if wide {
							hostBox = hostBox.Grow(1)
						} else {
							hostBox = hostBox.FillWidth()
						}
						hostBox.Gap(4).Children(func() {
							vivaui.Text(c, "目标主机 · IP 或主机名").Bold()
							vivaui.TextField(c.Key("tcp-host"), &host, "目标主机", "IP 或主机名")
						})
						p := vivaui.Column(c)
						if wide {
							p = p.Width(144)
						} else {
							p = p.FillWidth()
						}
						p.Gap(4).Children(func() {
							vivaui.Text(c, "端口 · 1–65535").Bold()
							vivaui.TextField(c.Key("tcp-port"), &port, "端口", "1–65535")
						})
					})
				} else {
					locked := state.active != networkIdle
					vivaui.Flow(c).FillWidth().Gap(10).Children(func() {
						vivaui.Column(c).Gap(4).Children(func() {
							vivaui.Text(c, "协议").Bold()
							vivaui.Select(c.Key("protocol"), &kind, []string{"socks5", "http", "https"}, strings.ToUpper).Width(110).Disabled(locked)
						})
						vivaui.Column(c).Gap(4).Children(func() {
							vivaui.Text(c, "代理地址").Bold()
							vivaui.TextField(c.Key("proxy-host"), &proxyHost, "代理地址", "127.0.0.1").Width(180).Disabled(locked)
						})
						vivaui.Column(c).Gap(4).Children(func() {
							vivaui.Text(c, "代理端口").Bold()
							vivaui.TextField(c.Key("proxy-port"), &proxyPort, "代理端口", "7890").Width(96).Disabled(locked)
						})
					})
					vivaui.Flow(c).FillWidth().Gap(4).Items(vivaui.Center).Children(func() {
						vivaui.Text(c, "常用端口").Muted()
						for _, p := range []string{"7890", "7891", "7892", "1080", "8080", "8118"} {
							b := vivaui.Button(c.Key(p), p).Small().Disabled(locked)
							if p != proxyPort {
								b = b.Outline()
							}
							if b.Clicked() {
								proxyPort = p
							}
						}
					})
					vivaui.Flow(c).Gap(6).Children(func() {
						auth := vivaui.Button(c.Key("auth"), "需要账号密码").Small().Disabled(locked)
						if !credentials {
							auth = auth.Outline()
						}
						if auth.Clicked() {
							credentials = !credentials
						}
						opts := vivaui.Button(c.Key("options"), "超时 / 证书校验").Small().Disabled(locked)
						if !options {
							opts = opts.Outline()
						}
						if opts.Clicked() {
							options = !options
						}
					})
					if credentials {
						vivaui.Text(c, "代理账号").Bold()
						vivaui.TextField(c.Key("username"), &username, "账号", "代理账号")
						vivaui.Text(c, "代理密码（明文输入）").Bold()
						vivaui.TextField(c.Key("password"), &password, "密码", "代理密码")
						vivaui.Wrap(c, "账号密码可重复使用，仅保留在本次运行中，不写入文件或测试结果。").Muted()
					}
					if options {
						vivaui.Text(c, "总超时 · 毫秒").Bold()
						vivaui.TextField(c.Key("timeout"), &timeoutText, "总超时（毫秒）", "500–30000 ms")
						vivaui.Checkbox(c.Key("tls"), &skipTLS, "跳过证书校验（结果不可信）")
					}
					vivaui.Wrap(c, "点击测试后，经代理向 5 个固定来源查询出口 IP。").Muted()
				}
				if vivaui.Button(c.Key("network-run"), state.button(tab)).Disabled(state.active != networkIdle).Clicked() {
					copyMessage = ""
					var addr string
					var err error
					var report func(context.Context) probeOutcome
					budget := networkProbeTimeout
					if tab == 0 {
						addr, err = networkAddress(host, port)
						report = func(ctx context.Context) probeOutcome {
							start := time.Now()
							status := networkProbeStatus(checkNetworkTCP(ctx, addr))
							return probeOutcome{target: addr, status: status, elapsed: time.Since(start).Round(time.Microsecond).String()}
						}
					} else {
						addr, err = networkAddress(proxyHost, proxyPort)
						proxy := &url.URL{Scheme: kind, Host: addr}
						addr = proxy.String()
						ms, e := strconv.Atoi(strings.TrimSpace(timeoutText))
						if e != nil || ms < 500 || ms > 30000 {
							err = errors.New("总超时必须是 500 至 30000 毫秒")
						}
						budget = time.Duration(ms) * time.Millisecond
						if credentials && (username != "" || password != "") {
							proxy.User = url.UserPassword(username, password)
						}
						insecure := skipTLS
						report = func(ctx context.Context) probeOutcome { return probe(ctx, proxy, insecure, proxySources) }
					}
					if err != nil {
						state.results[tab] = probeOutcome{status: err.Error()}
					} else {
						state.start(tab, addr)
						go func() {
							ctx, cancel := context.WithTimeout(context.Background(), budget)
							defer cancel()
							done <- report(ctx)
							inv.Invalidate()
						}()
					}
				}
			})
			o := state.results[tab]
			if o.status == "" {
				return
			}
			gx.SectionCard(c, "测试结果", func() {
				if len(o.readings) > 0 {
					if vivaui.Button(c.Key("copy-probe"), "复制结果").Outline().Small().Clicked() {
						if err := vivaui.SetClipboardText(o.copyText()); err != nil {
							copyMessage = "复制失败：" + err.Error()
						} else {
							copyMessage = "结果已复制"
						}
					}
					if copyMessage != "" {
						vivaui.Text(c, copyMessage).Muted()
					}
				}
				switch {
				case o.target == "":
					vivaui.Wrap(c, o.status).Color(c.Theme().Danger)
				default:
					label, detail, _ := strings.Cut(o.status, "：")
					fg := c.Theme().MutedForeground
					switch label {
					case "成功":
						fg = c.Theme().Success
					case "超时":
						fg = c.Theme().WarningColor()
					case "失败":
						fg = c.Theme().Danger
					}
					vivaui.Flow(c.Key("outcome")).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
						vivaui.Wrap(c, o.target).Mono().Bold()
						vivaui.Text(c, label).FontSize(11).Weight(vivaui.WeightMedium).Color(fg).Background(fg.WithAlpha(0.10).Over(c.Theme().Card)).PadX(8).PadY(2).Radius(6)
						if o.elapsed != "" {
							vivaui.Text(c, "耗时 "+o.elapsed).Muted().Shrink(0)
						}
					})
					if detail != "" {
						vivaui.Wrap(c, detail).FillWidth()
					}
					if len(o.readings) > 0 {
						wide := c.Bounds().Width >= 600
						if wide {
							vivaui.Row(c).FillWidth().Pad(8).Gap(10).Background(c.Theme().Muted).Children(func() {
								vivaui.Text(c, "检测来源").Width(152).Muted()
								vivaui.Text(c, "出口 IP / 失败原因").Grow(1).Muted()
								vivaui.Text(c, "耗时").Width(76).Muted()
							})
						}
						for i, r := range o.readings {
							k := c.KeyInt(i)
							if i > 0 {
								vivaui.Divider(k)
							}
							var row vivaui.Box
							if wide {
								row = vivaui.Row(k).Items(vivaui.Center)
							} else {
								row = vivaui.Column(k)
							}
							row.FillWidth().Pad(8).Gap(6).Children(func() {
								source := vivaui.Text(k, r.source).Bold()
								if wide {
									source.Width(152)
								}
								value := vivaui.Wrap(k, r.value)
								if wide {
									value.Grow(1)
								}
								if r.ok {
									value.Mono()
								} else {
									value.Color(c.Theme().Danger)
								}
								if wide {
									vivaui.Text(k, r.elapsed.String()).Width(76).Muted()
								} else {
									vivaui.Text(k, "耗时 "+r.elapsed.String()).Muted()
								}
							})
						}
					}
				}
			})
		})
	}
}
