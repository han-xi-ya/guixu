package main

// 局域网快传页：本机起 HTTP 传输站，同网段设备扫码/输地址互传文件与文本便签。
// 引擎在 internal/fileshare（数值、URL、日志文案全部后端算好，本页只搬运）。

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/skip2/go-qrcode"
	vivaapp "github.com/vivaui/viva/app"
	vivaui "github.com/vivaui/viva/ui"
	"guixu/internal/dataroot"
	"guixu/internal/platform/windows/lanneighbor"
	"guixu/internal/spec"
	gx "guixu/internal/ui"

	fsx "guixu/internal/fileshare"
)

// fileshareEventLimit 界面日志只回显最近这么多条（引擎侧另有环形账）。
const fileshareEventLimit = 80

// fileshareServer 是页与传输站的唯一接线：页面切来切去共用一台站，
// 退出程序时由装配层调 fileshareShutdown 收摊。
var (
	fileshareMu    sync.Mutex
	fileshareSrv   *fsx.Server
	fileshareQRSeq atomic.Uint64
)

func getFileshareServer() *fsx.Server {
	fileshareMu.Lock()
	defer fileshareMu.Unlock()
	if fileshareSrv == nil {
		fileshareSrv = fsx.New(fsx.Config{
			ShareDir: filepath.Join(dataroot.Root(), spec.FeatureFileshare),
			InboxDir: filepath.Join(dataroot.Root(), spec.FeatureFileshare, "inbox"),
		})
	}
	return fileshareSrv
}

// fileshareShutdown 停站释放端口（装配层退出钩子调用；未启动则无事发生）。
func fileshareShutdown() {
	fileshareMu.Lock()
	srv := fileshareSrv
	fileshareMu.Unlock()
	if srv != nil && srv.Running() {
		_ = srv.Stop()
	}
}

// fileshareHostHints 取本机私网 IPv4（网卡口径与局域网页同源：lanneighbor）。
// 一条都没有时返回空表并带一句如实的原因，URL 兜底交给后端。
func fileshareHostHints() ([]string, string) {
	addrs, err := lanneighbor.Addresses()
	if err != nil {
		return nil, "读取网卡失败：" + err.Error()
	}
	var hosts []string
	for _, a := range addrs {
		if a.IP.Is4() && a.IP.IsPrivate() {
			hosts = append(hosts, a.IP.String())
		}
	}
	if len(hosts) == 0 {
		return nil, "没有可用的私网 IPv4 网卡，当前只有本机能访问。"
	}
	return hosts, ""
}

// fileshareQRBitmap 把访问 URL 画成 ~224px 黑白二维码位图。
// 与 wifi/wechat 页同一手法（qrcode 矩阵直画像素，不走 PNG 回环），
// 但函数与位图序列自名自用，不与那两页互相依赖。
func fileshareQRBitmap(content string, side int) (vivaui.Bitmap, error) {
	q, err := qrcode.New(content, qrcode.Medium)
	if err != nil {
		return vivaui.Bitmap{}, err
	}
	rows := q.Bitmap()
	scale := max(1, side/len(rows))
	n := len(rows) * scale
	pix := make([]byte, n*n*4)
	for y := range n {
		for x := range n {
			v := byte(255)
			if rows[y/scale][x/scale] {
				v = 0
			}
			j := 4 * (y*n + x)
			pix[j], pix[j+1], pix[j+2], pix[j+3] = v, v, v, 255
		}
	}
	return vivaui.Bitmap{Pix: pix, Width: n, Height: n, Stride: n * 4, ID: 1<<50 | fileshareQRSeq.Add(1)}, nil
}

// fileshareEventQueue 是 HTTP 工作协程与窗口线程之间的传话筒（lanProgress 同形）：
// 事件即入即唤醒，窗口线程按帧折叠上屏。
type fileshareEventQueue struct {
	mu    sync.Mutex
	items []fsx.Event
}

func (q *fileshareEventQueue) publish(e fsx.Event) {
	q.mu.Lock()
	q.items = append(q.items, e)
	q.mu.Unlock()
}

func (q *fileshareEventQueue) take() []fsx.Event {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := q.items
	q.items = nil
	return out
}

func newFileshareView(inv *vivaapp.Invalidator) func(vivaui.C) {
	srv := getFileshareServer()
	queue := &fileshareEventQueue{}
	wake := func() {
		if !inv.Post(func() {}) {
			inv.Invalidate()
		}
	}
	srv.SetOnEvent(func(e fsx.Event) { queue.publish(e); wake() })

	portText := strconv.Itoa(fsx.DefaultPort)
	shareDir, inboxDir := func() (string, string) {
		cfg := srv.Config()
		return cfg.ShareDir, cfg.InboxDir
	}()
	var notice, copyMessage, hint string
	var events []fsx.Event
	var qrURL string
	var qrBitmap vivaui.Bitmap
	var qrErr string
	merge := func() {
		if fresh := queue.take(); len(fresh) > 0 {
			events = append(events, fresh...)
			if len(events) > fileshareEventLimit {
				events = events[len(events)-fileshareEventLimit:]
			}
		}
	}
	return func(c vivaui.C) {
		merge()
		st := srv.Status()
		shell := gx.PageShell{
			ID:      spec.FeatureFileshare,
			Kind:    "网络工具",
			Title:   "局域网快传",
			Summary: "本机起一个传输站，同网段手机/电脑扫码即可互传文件与文本；令牌即钥匙，用完请停止。",
			Scroll:  func(string) string { return "滚动快传状态" },
		}
		shell.View(c, func(string) {
			vivaui.Wrap(c, "启动后同网段任何拿到访问地址的设备都能读写分享目录，地址外泄等于钥匙外泄；"+
				"只在对自家开放的网络上使用，用完点「停止」。").Color(c.Theme().WarningColor())

			gx.SectionCard(c, "传输站", func() {
				vivaui.Flow(c).FillWidth().Gap(10).Items(vivaui.Center).Children(func() {
					vivaui.Column(c).Gap(4).Children(func() {
						vivaui.Text(c, "监听端口").Bold()
						vivaui.TextField(c.Key("fileshare-port"), &portText, "端口", "1-65535").Width(110).Disabled(st.Running)
					})
					if st.Running {
						if vivaui.Button(c.Key("fileshare-stop"), "停止传输站").Outline().Clicked() {
							if err := srv.Stop(); err != nil {
								notice = "停止失败：" + err.Error()
							} else {
								notice, copyMessage, hint = "", "", ""
							}
						}
					} else if vivaui.Button(c.Key("fileshare-start"), "启动传输站").Clicked() {
						notice, copyMessage = "", ""
						port, err := strconv.Atoi(strings.TrimSpace(portText))
						if err != nil || port < 1 || port > 65535 {
							err = fmt.Errorf("端口需为 1 至 65535 的整数")
						}
						if err == nil {
							if strings.TrimSpace(shareDir) == "" {
								err = fmt.Errorf("请先填写分享根目录")
							} else if fi, e := os.Stat(shareDir); e == nil && !fi.IsDir() {
								err = fmt.Errorf("分享根目录不是目录：%s", shareDir)
							}
						}
						if err != nil {
							notice = err.Error()
						} else {
							hosts, why := fileshareHostHints()
							hint = why
							srv.SetConfig(fsx.Config{Port: port, ShareDir: shareDir, InboxDir: inboxDir, HostHints: hosts})
							if err := srv.Start(); err != nil {
								notice = err.Error()
							}
						}
						st = srv.Status()
					}
					if st.Running && vivaui.Button(c.Key("fileshare-refresh"), "刷新网卡").Outline().Small().Clicked() {
						hosts, why := fileshareHostHints()
						hint = why
						if len(hosts) > 0 {
							srv.SetHostHints(hosts)
							st = srv.Status()
						}
					}
				})
				if !st.Running {
					networkEmptyPanel(c, "传输站未启动", "确认分享根目录后点「启动传输站」；页面地址与二维码会自动出现在这里。")
				} else {
					vivaui.Row(c).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
						vivaui.Text(c, "运行中 · 端口 "+strconv.Itoa(st.Port)).Bold().Color(c.Theme().Success).Grow(1)
						vivaui.Text(c, "启动于 "+st.StartedAt.Format("15:04:05")).Muted().FontSize(12)
					})
					if hint != "" {
						vivaui.Wrap(c, hint).Color(c.Theme().WarningColor()).FontSize(12)
					}
					for i, u := range st.URLs {
						vivaui.Row(c.KeyInt(i)).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
							vivaui.Text(c.KeyInt(i).Key("u"), u).Mono().FontSize(13).Grow(1)
							if vivaui.Button(c.KeyInt(i).Key("copy"), "复制").Outline().Small().Clicked() {
								if err := vivaui.SetClipboardText(u); err != nil {
									copyMessage = "复制失败：" + err.Error()
								} else {
									copyMessage = "访问地址已复制"
								}
							}
						})
					}
					vivaui.Row(c).FillWidth().Gap(14).Items(vivaui.Center).Children(func() {
						vivaui.Text(c, fmt.Sprintf("上传 %d 项", st.Uploads)).Muted()
						vivaui.Text(c, fmt.Sprintf("下载 %d 次", st.Downloads)).Muted()
						vivaui.Text(c, fmt.Sprintf("便签 %d 条", st.Notes)).Muted()
						vivaui.Text(c, "上行 "+st.BytesUpText+" · 下行 "+st.BytesDownText).Muted()
					})
				}
				if copyMessage != "" {
					vivaui.Text(c, copyMessage).Muted()
				}
				if notice != "" {
					vivaui.Wrap(c, notice).Color(c.Theme().Danger)
				}
			})

			if st.Running && len(st.URLs) > 0 {
				gx.SectionCard(c, "扫码访问", func() {
					target := st.URLs[0]
					if target != qrURL {
						qrURL = target
						bm, err := fileshareQRBitmap(target, 224)
						qrBitmap, qrErr = bm, ""
						if err != nil {
							qrErr = "二维码渲染失败：" + err.Error()
						}
					}
					if qrErr != "" {
						vivaui.Wrap(c, qrErr).Color(c.Theme().Danger)
					} else {
						vivaui.Row(c).FillWidth().Gap(12).Items(vivaui.Start).Children(func() {
							vivaui.Image(c.Key("fileshare-qr"), qrBitmap).Size(224, 224).Shrink(0)
							vivaui.Column(c).Gap(4).Children(func() {
								vivaui.Wrap(c, "用手机相机或任意扫码工具扫这个码，浏览器会直接打开收件台。").Muted()
								if len(st.URLs) > 1 {
									vivaui.Wrap(c, "多网卡时二维码只对应第一个地址，上面列表可逐个复制换用。").Muted().FontSize(12)
								}
							})
						})
					}
				})
			}

			gx.SectionCard(c, "目录", func() {
				vivaui.Column(c).FillWidth().Gap(4).Children(func() {
					vivaui.Text(c, "分享根目录 · 访客可见的全部文件").Bold()
					vivaui.TextField(c.Key("fileshare-share"), &shareDir, "分享根目录", filepath.Join(dataroot.Root(), spec.FeatureFileshare)).Disabled(st.Running)
				})
				vivaui.Column(c).FillWidth().Gap(4).Children(func() {
					vivaui.Text(c, "收件夹 · 访客上传的落盘处").Bold()
					vivaui.TextField(c.Key("fileshare-inbox"), &inboxDir, "收件夹", "默认 分享根目录/inbox").Disabled(st.Running)
				})
				if st.Running {
					vivaui.Wrap(c, "运行中改目录无效：先停止再改，避免访客正读的文件突然换根。").Muted().FontSize(12)
				} else {
					vivaui.Wrap(c, "只分享这一个目录；路径穿越与盘符注入在引擎侧三道检查一律拒绝。").Muted().FontSize(12)
				}
			})

			gx.SectionCard(c, fmt.Sprintf("传输日志 · %d", len(events)), func() {
				if len(events) > 0 && vivaui.Button(c.Key("fileshare-clear-log"), "清空日志").Outline().Small().Clicked() {
					events = nil
				}
				if len(events) == 0 {
					networkEmptyPanel(c, "暂无传输动静", "启动后每一次下载、上传、便签与拒绝访问都会记在这里。")
					return
				}
				for i := len(events) - 1; i >= 0 && i >= len(events)-fileshareEventLimit; i-- {
					e := events[i]
					key := c.KeyInt(i)
					if i != len(events)-1 {
						vivaui.Divider(key)
					}
					vivaui.Row(key).FillWidth().Gap(8).Children(func() {
						vivaui.Text(key, e.At.Format("15:04:05")).Mono().FontSize(12).Muted()
						vivaui.Wrap(key, e.Text).FontSize(13).Grow(1)
					})
				}
			})
		})
	}
}
