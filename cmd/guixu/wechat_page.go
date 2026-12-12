package main

// wechat_page.go 是「微信 ClawBot」功能页：多账号扫码绑定、长轮询收消息、
// 文字/图片/文件收发。协议与服务全在 internal/wechat，本页只翻话
// （状态词、尺寸、时间串由服务算好——ui-numeric-single-source 口径）。
// 版面：外壳双标签「绑定与账号 / 消息收发」，消息区不挤占绑定主视区；
// 扫码进行中二维码大位居中，四态（等待扫码/已扫待确认/已绑定/过期出错）
// 用徽标色调一眼分清。二维码位图与 Wi-Fi 密码页同一手法：qrcode 矩阵直画
// 像素，不走 PNG 回环；载荷按跨线契约取 info.ScanContent()。

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"sync"
	"sync/atomic"
	"time"

	"github.com/skip2/go-qrcode"
	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	vivaui "github.com/vivaui/viva/ui"

	"guixu/internal/spec"
	gx "guixu/internal/ui"
	wx "guixu/internal/wechat"
)

// 本页标签词单源（§2.1 口径：标签字符串只在这一处定义）。
const (
	wechatTabBind = "绑定与账号"
	wechatTabMsg  = "消息收发"
)

// wechatQRSize 是二维码位图的绘制边长（像素），页面展示与生成同一枚数。
const wechatQRSize = 264

var wechatQRSerial atomic.Uint64

// wechatPNGBitmap 把任意 PNG 字节解码成 viva 位图（BGRA 通道序，与软件 logo 同口径）。
func wechatPNGBitmap(data []byte) (vivaui.Bitmap, error) {
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return vivaui.Bitmap{}, err
	}
	b := src.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), src, b.Min, draw.Src)
	p := rgba.Pix
	for j := 0; j < len(p); j += 4 {
		p[j], p[j+2] = p[j+2], p[j]
	}
	return vivaui.Bitmap{Pix: p, Width: rgba.Bounds().Dx(), Height: rgba.Bounds().Dy(), Stride: rgba.Stride, ID: 1<<49 | wechatQRSerial.Add(1)}, nil
}

// wechatQRBitmap 把待编码内容画成 ~264px 的黑白位图。
func wechatQRBitmap(content string, side int) (vivaui.Bitmap, error) {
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
	return vivaui.Bitmap{Pix: pix, Width: n, Height: n, Stride: n * 4, ID: 1<<49 | wechatQRSerial.Add(1)}, nil
}

// wxQRPhase 把服务层状态词（models.go 封闭词表：wait|scaned|confirmed|expired|
// scaned_but_redirect|binded_redirect|verify_code_blocked|need_verifycode*，外加页面
// 自用的 error）翻成屏面话：徽标文案、色调、二维码是否罩灰。词表之外的值按等待
// 处理（服务是新词的唯一出处，页面只翻话不猜义）。
func wxQRPhase(state string) (label string, tone gx.BadgeTone, dim bool) {
	switch state {
	case wx.QRStatusScaned, wx.QRStatusScanedRedirect:
		return "已扫码 · 待手机确认", gx.BadgeWarning, false
	case wx.QRStatusConfirmed:
		return "已绑定", gx.BadgeAccent, true
	case wx.QRStatusExpired:
		return "已过期", gx.BadgeDanger, true
	case wx.QRStatusBindedRedirect:
		return "该机器人已绑定过", gx.BadgeDanger, true
	case wx.QRStatusVerifyCodeBlocked:
		return "PIN 连错被锁", gx.BadgeDanger, true
	case "error":
		return "出错", gx.BadgeDanger, true
	default:
		return "等待扫码", gx.BadgeNeutral, false
	}
}

// wxQRStateTerminal 报告页面态是否终态（停轮询协程，重取由按钮驱动）。
// scaned_but_redirect 非终态：服务已自动切主机续轮。
func wxQRStateTerminal(state string) bool {
	switch state {
	case wx.QRStatusConfirmed, wx.QRStatusExpired, wx.QRStatusBindedRedirect, wx.QRStatusVerifyCodeBlocked, "error":
		return true
	}
	return wx.QRStatusNeedsVerifyCode(state)
}

// wxQRTerminal 报告该轮询回执是否该收摊：err 非空即终（含 res 同非空的半确认），
// 否则看状态词。
func wxQRTerminal(res *wx.QRStatus, err error) bool {
	return err != nil || (res != nil && wxQRStateTerminal(res.Status))
}

// wxPreview 是入站图片预览的异步现场。
type wxPreview struct {
	bitmap vivaui.Bitmap
	loaded bool
	errMsg string
}

// wechatPage 画微信 ClawBot 页。svc 生命周期归装配层（随窗口起停），本页只读状态、投意图。
func wechatPage(inv *vivaapp.Invalidator, svc *wx.Service) func(vivaui.C) {
	tabState := ""
	selected := ""
	var notice, noticeKind string // noticeKind："" 中性 | "ok" 成事 | "err" 坏事
	// 扫码绑定现场
	var qrToken, qrState, qrNote, remark string
	var qrBitmap vivaui.Bitmap
	var qrGen int // 代数：旧轮询协程经代数比对自我作废，重新取码/关闭不留尾巴
	var qrCancel context.CancelFunc
	// 发送现场
	var input, attach, target string
	// 预览缓存（attachmentID → 现场）
	var pvMu sync.Mutex
	previews := map[string]*wxPreview{}
	// 账号行 ⋯ 菜单的开合位（每账号一个稳定地址，Menu 的 scope 认指针）
	menuOpen := map[string]*bool{}

	// 分段绘制器（先声明后赋值：返回闭包按页签调用它们）。
	var drawBindTab func(vivaui.C, []wx.AccountView)
	var drawAccountCard func(vivaui.C, wx.AccountView)
	var drawMsgTab func(vivaui.C, []wx.AccountView)

	setNotice := func(kind, msg string) { noticeKind, notice = kind, msg }

	stopQR := func() {
		qrGen++
		if qrCancel != nil {
			qrCancel()
			qrCancel = nil
		}
		qrToken, qrBitmap, qrState, qrNote = "", vivaui.Bitmap{}, "", ""
	}

	startQR := func() {
		info, err := svc.GetLoginQRCode()
		if err != nil {
			setNotice("err", "取二维码失败："+err.Error())
			return
		}
		// 跨线契约：图形载荷走 ScanContent()（优先 qrcode_img_content，空则回退 token）；
		// 状态轮询仍用 token（qrToken），两者不混用。
		bm, err := wechatQRBitmap(info.ScanContent(), wechatQRSize)
		if err != nil {
			setNotice("err", "二维码渲染失败："+err.Error())
			return
		}
		notice, noticeKind = "", ""
		qrCancelSafe := qrCancel
		qrCancel = nil
		if qrCancelSafe != nil {
			qrCancelSafe()
		}
		qrToken, qrBitmap, qrState, qrNote = info.QRCode, bm, wx.QRStatusWait, "请用系统微信扫描上方二维码，并在手机上确认授权。"
		tabState = "" // 绑定现场是主角：拉码即切回「绑定与账号」页
		gen := qrGen
		ctx, cancel := context.WithCancel(context.Background())
		qrCancel = cancel
		go func(ctx context.Context, code string, gen int) {
			for ctx.Err() == nil {
				res, err := svc.CheckQRStatus(code, remark)
				apply := func() {
					if gen != qrGen {
						return
					}
					if err != nil {
						// res 与 err 可能同非空（confirmed 但凭证不全，绑定未完成）：按 err 如实显示，停轮此码。
						qrState, qrNote = "error", "轮询失败："+err.Error()+"，可重新取码。"
						return
					}
					switch {
					case res.Status == wx.QRStatusConfirmed:
						qrState, qrNote = res.Status, "已确认，账号已入账并开启监听；可在「消息收发」页查看会话。"
					case res.Status == wx.QRStatusScanedRedirect:
						qrState, qrNote = wx.QRStatusScaned, "已扫码，网关已切换轮询主机续轮；请在手机微信里点确认授权。"
					case res.Status == wx.QRStatusBindedRedirect:
						qrState, qrNote = res.Status, "该机器人此前已绑定过，网关不再签发新凭证；请重新取码绑定别的机器人，或直接使用已入账账号。"
					case res.Status == wx.QRStatusVerifyCodeBlocked:
						qrState, qrNote = res.Status, "PIN 连错已被锁定，须重新取码扫码。"
					case wx.QRStatusNeedsVerifyCode(res.Status):
						qrState, qrNote = "error", "手机端要求回填 PIN 数字，本工具无 PIN 输入面；请重新取码扫码。"
					case res.Status == wx.QRStatusExpired:
						qrState, qrNote = res.Status, "二维码已过期，请重新获取。"
					case res.Status == wx.QRStatusScaned:
						qrState, qrNote = res.Status, "已扫码，请在手机微信里点确认授权。"
					case res.Status == wx.QRStatusWait:
						qrState, qrNote = res.Status, "请用系统微信扫描上方二维码，并在手机上确认授权。"
					default:
						// 词表外的新词：如实报词，不猜义、不折成等待。
						qrState, qrNote = res.Status, "服务返回未识别状态「"+res.Status+"」，继续轮询中，请留意手机微信端提示。"
					}
				}
				if !inv.Post(apply) {
					apply()
					inv.Invalidate()
				}
				if wxQRTerminal(res, err) {
					return // 终态收摊：屏面留话，重取由按钮驱动
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(800 * time.Millisecond):
				}
			}
		}(ctx, info.QRCode, gen)
	}

	requestPreview := func(id string) {
		pvMu.Lock()
		pv, ok := previews[id]
		if !ok {
			pv = &wxPreview{}
			previews[id] = pv
		} else if pv.loaded || pv.bitmap.Width > 0 {
			pvMu.Unlock()
			return
		}
		pending := pv.errMsg == "" && pv.bitmap.Width == 0 && !pv.loaded
		pv.errMsg = ""
		pvMu.Unlock()
		if !pending {
			return
		}
		go func(id string) {
			data, err := svc.PreviewInboundImage(id)
			var bm vivaui.Bitmap
			if err == nil {
				bm, err = wechatPNGBitmap(data)
			}
			pvMu.Lock()
			p := previews[id]
			if p != nil {
				if err != nil {
					p.errMsg = err.Error()
				} else {
					p.bitmap, p.loaded = bm, true
				}
			}
			pvMu.Unlock()
			inv.Invalidate()
		}(id)
	}

	return func(c vivaui.C) {
		accounts := svc.Accounts()
		if selected != "" {
			found := false
			for _, a := range accounts {
				if a.ID == selected {
					found = true
				}
			}
			if !found {
				selected = ""
			}
		}
		if selected == "" && len(accounts) > 0 {
			selected = accounts[0].ID
		}
		shell := gx.PageShell{
			ID:      spec.FeatureWechat,
			Kind:    "网络工具",
			Title:   "微信 ClawBot",
			Summary: "经微信 ClawBot（iLink）网关收发本机微信的消息：扫码绑定、长轮询接收、文字与图片文件推送。",
			Scroll:  func(string) string { return "滚动微信 ClawBot 页" },
		}
		shell.View(c, func(string) {
			vivaui.Wrap(c, "凭据与消息只存本机数据根；收发是真实出网动作（腾讯 iLink/CDN 端点恒定直连，不走系统代理）。"+
				"协议限制：绑定后需手机端主动发一条消息建立会话；每下发 10 次或超 24 小时需再主动对话续期，发送被拒时先激活会话再试。").Muted()
			if notice != "" {
				vivaui.Wrap(c, notice).Color(c.Theme().Danger)
			}

			gx.SectionCard(c, fmt.Sprintf("绑定账号 · %d", len(accounts)), func() {
				if len(accounts) == 0 {
					vivaui.Wrap(c, "还没有账号：可填备注名（留空自动起名），点「扫码绑定新账号」，用微信扫码确认。").Muted()
				}
				for _, a := range accounts {
					row := c.Key("acc-" + a.ID)
					vivaui.Column(row).FillWidth().Gap(4).Pad(10).Radius(8).
						Background(c.Theme().Card).Border(1, c.Theme().Border).Children(func() {
						vivaui.Row(row).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
							vivaui.Text(row, a.RemarkName).Bold().Grow(1)
							if a.IsListening {
								vivaui.Text(row, "监听中").Color(c.Theme().Success)
							} else {
								vivaui.Text(row, "未监听").Muted()
							}
							if a.HasContextToken {
								vivaui.Text(row, "会话已建立 · "+a.ContextTokenUpdatedAt).Muted()
							} else {
								vivaui.Text(row, "无会话令牌").Color(c.Theme().Danger)
							}
						})
						vivaui.Row(row).FillWidth().Gap(6).Items(vivaui.Center).Children(func() {
							if !a.IsListening && vivaui.Button(row.Key("start"), "启动监听").Small().Outline().Clicked() {
								if err := svc.StartAccountListener(a.ID); err != nil {
									notice = err.Error()
								}
							}
							if a.IsListening && vivaui.Button(row.Key("stop"), "停止监听").Small().Outline().Clicked() {
								_ = svc.StopAccountListener(a.ID)
							}
								}
							}
							}
								}
								stopQR()
							}
						})
					})
				}
				vivaui.Row(c.Key("bind")).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
					vivaui.TextField(c.Key("bind-remark"), &remark, "新账号备注名", "如：告警通知号").Grow(1)
					if vivaui.Button(c.Key("bind-qr"), "扫码绑定新账号").Disabled(qrBusy).Clicked() {
						startQR()
					}
				})
			})

			if qrCode != "" {
				gx.SectionCard(c, "扫码绑定", func() {
					vivaui.Row(c.Key("qr-row")).FillWidth().Gap(12).Items(vivaui.Start).Children(func() {
						vivaui.Image(c.Key("qr-img"), qrBitmap).Size(264, 264).Shrink(0)
						vivaui.Column(c).Gap(6).Grow(1).Children(func() {
							vivaui.Text(c, map[string]string{
								"wait": "状态：等待扫码", "scaned": "状态：已扫码待确认", "error": "状态：出错",
							}[qrState]).Bold()
							vivaui.Wrap(c, qrNote).Muted()
							vivaui.Flow(c).Gap(6).Children(func() {
								if vivaui.Button(c.Key("qr-retry"), "重新取码").Small().Outline().Clicked() {
									stopQR()
									startQR()
								}
								if vivaui.Button(c.Key("qr-close"), "关闭绑定").Small().Outline().Clicked() {
									stopQR()
								}
							})
						})
					})
				})
			}

			if selected != "" {
				entries := svc.Chat(selected)
				gx.SectionCard(c, fmt.Sprintf("消息流 · %d（旧→新）", len(entries)), func() {
					if len(entries) == 0 {
						vivaui.Wrap(c, "暂无消息：手机端给 ClawBot 发一条消息，或点上方「刷新会话」拉一轮。").Muted()
					}
					for i, e := range entries {
						key := c.Key(fmt.Sprintf("msg-%d", i))
						vivaui.Row(key).FillWidth().Gap(8).Items(vivaui.Start).
							Justify(map[bool]vivaui.Align{true: vivaui.End, false: vivaui.Start}[e.Outgoing]).
							Children(func() {
								vivaui.Column(key).Gap(2).Width(560).Pad(8).Radius(8).
									Background(c.Theme().Card).Border(1, c.Theme().Border).Children(func() {
									head := map[bool]string{true: "发送", false: "收到"}[e.Outgoing] + " · " + e.Time
									if e.From != "" && !e.Outgoing {
										head += " · 来自 " + e.From
									}
									vivaui.Text(key, head).Muted()
									if e.Text != "" {
										vivaui.Wrap(key, e.Text)
									}
									if e.FileName != "" {
										line := map[int]string{2: "图片", 4: "文件"}[e.Type] + "：" + e.FileName
										if e.SizeText != "" {
											line += " · " + e.SizeText
										}
									}
									if e.AttachmentError != "" {
										vivaui.Wrap(key, "附件不可用："+e.AttachmentError).Color(c.Theme().Danger)
									}
									if e.AttachmentID != "" {
										pvMu.Lock()
										pv := previews[e.AttachmentID]
										pvMu.Unlock()
										if pv != nil && pv.bitmap.Width > 0 {
											vivaui.Image(key.Key("pv"), pv.bitmap).Size(180, 180).Shrink(0)
										}
										if pv != nil && pv.errMsg != "" {
											vivaui.Wrap(key, "预览失败："+pv.errMsg).Color(c.Theme().Danger)
										}
											}
											}
									}
								})
							})
					}
				})

				gx.SectionCard(c, "发送", func() {
					vivaui.Column(c.Key("send")).FillWidth().Gap(6).Children(func() {
						vivaui.TextField(c.Key("send-target"), &target, "目标用户 ID（留空按账号默认回落）", "一般不用填")
						vivaui.TextField(c.Key("send-text"), &input, "消息内容", "要发送的文字")
						if vivaui.Button(c.Key("send-go"), "发送文字").Clicked() && input != "" {
							if err := svc.SendText(selected, target, input); err != nil {
								notice = err.Error()
							} else {
								input = ""
								notice = ""
							}
						}
						vivaui.TextField(c.Key("send-attach"), &attach, "附件本地路径", "如 C:\\Users\\me\\Pictures\\shot.png")
						vivaui.Flow(c).Gap(6).Children(func() {
							if vivaui.Button(c.Key("send-img"), "发送图片").Small().Outline().Clicked() && attach != "" {
								if err := svc.SendImage(selected, target, attach); err != nil {
									notice = err.Error()
								} else {
									notice = "图片已发送。"
								}
							}
							if vivaui.Button(c.Key("send-file"), "发送文件").Small().Outline().Clicked() && attach != "" {
								if err := svc.SendFile(selected, target, attach); err != nil {
									notice = err.Error()
								} else {
									notice = "文件已发送。"
								}
							}
						})
					})
				})
			})
		})
	}
}
