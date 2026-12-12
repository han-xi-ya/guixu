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
	"strconv"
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

// 扫码现场的两个协议口径（对照官方 openclaw-weixin login-qr.ts）：
// 轮询连续网络失败达到上限即明说连不上（官方把网络错误折成 wait 静默续轮，归墟不折）；
// 二维码过期自动换码次数上限（官方 MAX_QR_REFRESH_COUNT=3，超限停止并如实提示）。
const (
	// 轮询连续网络失败上限（官方把网络错误折成 wait 静默续轮，归墟不折）。
	wxQRFailLimit = 3
	// 二维码过期自动换码上限（官方 MAX_QR_REFRESH_COUNT=3，超限停止并如实提示）。
	wxQRRefreshLimit = 3
	// wxQRLifetimeSec 是微信登录码有效期的实测地板值（真机两轮探针：120s 仍在、145s 已过期，
	// 服务端不下发 TTL）。倒计时只作「预计剩余」提示；过期动作一律以服务端 expired 词为准，
	// 页面绝不自判过期。
	wxQRLifetimeSec = 120
	// 预计剩余低于此秒数即临期变色。
	wxQRWarnLeftSec = 30
)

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

// wxTokenAge 把服务层的令牌更新时刻翻成新鲜度话（超 24h 提示续期——
// 协议明载每下发 10 次或超 24 小时需再主动对话续期，界面在账号卡上直接提醒）。
func wxTokenAge(updatedAt string) (string, bool) {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", updatedAt, time.Local)
	if err != nil {
		return "令牌更新 " + updatedAt, false
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "令牌更新 刚刚", false
	case d < 24*time.Hour:
		return "令牌更新 " + strconv.Itoa(int(d.Minutes())) + " 分钟前", false
	default:
		return "令牌更新已 " + strconv.Itoa(int(d.Hours())) + " 小时，超 24 小时建议刷新会话", true
	}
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
	var qrFetching bool                     // 取码在途（后台网络）
	var qrShownAt time.Time                 // 当前码上屏时刻（倒计时读数）
	var qrRefresh int                       // 本轮绑定已自动换码次数
	var pendingDelID, pendingDelName string // 解绑确认闸中的账号
	var qrGen int                           // 代数：旧轮询协程经代数比对自我作废，重新取码/关闭不留尾巴
	var qrCancel context.CancelFunc
	// 发送现场
	var input, attach, target string
	// 重命名现场（行内编辑，替代 hanxi 的独立重命名模态）
	var renaming, renameVal string
	// 在途的网络动作名（发送/刷新等是同步出网调用，直接跑在 UI 线程会冻屏；
	// 一律进 goroutine + inv.Post 回收，同一时刻只放行一件——hanxi 的
	// isSending/refreshingToken 闸同款口径，按钮在途禁用、屏上有徽标）。
	var busy string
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

	// runBusy 把一件同步网络动作挪到后台：label 上屏作在途徽标并闸住其它动作，
	// fn 在协程里跑（只碰 svc，不读界面变量——需要的值在投协程前捕获好），
	// 回执经 inv.Post 回 UI 线程。
	runBusy := func(label string, fn func() (kind, msg string)) {
		if busy != "" {
			return
		}
		busy = label
		go func() {
			kind, msg := fn()
			done := func() { busy, noticeKind, notice = "", kind, msg }
			if !inv.Post(done) {
				done()
				inv.Invalidate()
			}
		}()
	}

	stopQR := func() {
		qrGen++
		if qrCancel != nil {
			qrCancel()
			qrCancel = nil
		}
		qrToken, qrBitmap, qrState, qrNote, qrFetching = "", vivaui.Bitmap{}, "", "", false
		qrShownAt = time.Time{}
	}

	// beginQR 在取码成功后（UI 线程）开轮询现场：旧协程经代数作废，新协程接力。
	var startQR func()
	beginQR := func(token string, bm vivaui.Bitmap, gen int) {
		if gen != qrGen {
			return
		}
		notice, noticeKind = "", ""
		qrCancelSafe := qrCancel
		qrCancel = nil
		if qrCancelSafe != nil {
			qrCancelSafe()
		}
		qrToken, qrBitmap, qrState, qrNote, qrFetching = token, bm, wx.QRStatusWait, "请用系统微信扫描上方二维码，并在手机上确认授权。", false
		qrShownAt = time.Now()
		tabState = "" // 绑定现场是主角：拉码即切回「绑定与账号」页
		ctx, cancel := context.WithCancel(context.Background())
		qrCancel = cancel
		go func(ctx context.Context, code string, gen int) {
			fails := 0
			for ctx.Err() == nil {
				res, err := svc.CheckQRStatus(code, remark)
				if err != nil {
					fails++
				} else {
					fails = 0
				}
				giveUp := err != nil && fails >= wxQRFailLimit
				apply := func() {
					if gen != qrGen {
						return
					}
					if err != nil {
						// res 与 err 可能同非空（confirmed 但凭证不全）：按 err 如实显示。
						// 连续失败不静默（hanxi 轮询 catch{} 零反馈）：1-2 次报重试进度，3 次明说连不上。
						if giveUp {
							qrState, qrNote = "error", "连接不上：状态查询连续 "+strconv.Itoa(fails)+" 次失败（"+err.Error()+"）。请检查网络后点「重新获取二维码」。"
						} else {
							qrNote = "网络重试 " + strconv.Itoa(fails) + "/" + strconv.Itoa(wxQRFailLimit) + "：" + err.Error() + "，继续查询中。"
						}
						return
					}
					switch {
					case res.Status == wx.QRStatusConfirmed:
						qrState, qrNote = res.Status, "已绑定并选中该账号；点「完成」直达消息收发。"
						// 绑定成功去向：自动选中新账号（按网关回传的 bot 标识对账）。
						for _, acc := range svc.Accounts() {
							if res.IlinkBotID != "" && acc.IlinkBotID == res.IlinkBotID {
								selected = acc.ID
							}
						}
					case res.Status == wx.QRStatusScanedRedirect:
						qrState, qrNote = wx.QRStatusScaned, "已扫码，已切换微信服务器继续查询；请在手机微信里点确认授权。"
					case res.Status == wx.QRStatusBindedRedirect:
						qrState, qrNote = res.Status, "该机器人此前已绑定过，微信侧不再签发新凭证；请重新取码绑定别的机器人，或直接使用已入账账号。"
					case res.Status == wx.QRStatusVerifyCodeBlocked:
						qrState, qrNote = res.Status, "手机上数字连错已被锁定，须重新取码扫码。"
					case wx.QRStatusNeedsVerifyCode(res.Status):
						qrState, qrNote = "error", "手机端要求回填数字验证码，本工具无输入面；请重新取码扫码。"
					case res.Status == wx.QRStatusExpired:
						// 过期先提示、后自动换码（上限 3 次，对齐官方口径）；超限停下如实说。
						if qrRefresh < wxQRRefreshLimit {
							qrRefresh++
							qrState, qrNote = res.Status, "二维码已过期，稍候自动换码（第 "+strconv.Itoa(qrRefresh)+"/"+strconv.Itoa(wxQRRefreshLimit)+" 次）。"
							// 先让提示上屏一拍再换码；期间用户手动操作（代数或状态变化）即作废本次自动换码。
							swapGen := gen
							go func() {
								time.Sleep(1500 * time.Millisecond)
								swap := func() {
									if swapGen == qrGen && qrState == wx.QRStatusExpired {
										stopQR()
										startQR()
									}
								}
								if !inv.Post(swap) {
									swap()
									inv.Invalidate()
								}
							}()
						} else {
							qrState, qrNote = res.Status, "二维码连续过期 "+strconv.Itoa(wxQRRefreshLimit)+" 次，已停止自动换码；请确认手机在线后手动重新获取。"
						}
					case res.Status == wx.QRStatusScaned:
						qrState, qrNote = res.Status, "已扫码，请在手机微信里点确认授权。"
					case res.Status == wx.QRStatusWait:
						qrState, qrNote = res.Status, "请用系统微信扫描上方二维码，并在手机上确认授权。"
					default:
						// 词表外的新词：如实报词，不猜义、不折成等待。
						qrState, qrNote = res.Status, "微信返回未识别状态「"+res.Status+"」，继续查询中，请留意手机微信端提示。"
					}
				}
				if !inv.Post(apply) {
					apply()
					inv.Invalidate()
				}
				if giveUp {
					return // 连不上：屏面留话，重试由按钮驱动
				}
				if res != nil && wxQRStateTerminal(res.Status) {
					return // 终态收摊（过期换码已另投协程），重取由按钮驱动
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(800 * time.Millisecond):
				}
			}
		}(ctx, token, gen)
	}

	// startQR 把取码（同步网络，超时 15s）与画码挪进后台，UI 线程只亮「取码中」占位；
	// 跨线契约：图形载荷走 ScanContent()（优先 qrcode_img_content，空则回退 token），
	// 状态轮询仍用 token，两者不混用。
	startQR = func() {
		if qrFetching || qrToken != "" {
			return
		}
		qrFetching = true
		gen := qrGen
		go func() {
			info, err := svc.GetLoginQRCode()
			if err != nil {
				fail := func() {
					if gen == qrGen {
						qrFetching = false
						setNotice("err", "取二维码失败："+err.Error())
					}
				}
				if !inv.Post(fail) {
					fail()
					inv.Invalidate()
				}
				return
			}
			bm, err := wechatQRBitmap(info.ScanContent(), wechatQRSize)
			if err != nil {
				fail := func() {
					if gen == qrGen {
						qrFetching = false
						setNotice("err", "二维码渲染失败："+err.Error())
					}
				}
				if !inv.Post(fail) {
					fail()
					inv.Invalidate()
				}
				return
			}
			open := func() { beginQR(info.QRCode, bm, gen) }
			if !inv.Post(open) {
				open()
				inv.Invalidate()
			}
		}()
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

	// ---- 绑定与账号 ----
	drawBindTab = func(c vivaui.C, accounts []wx.AccountView) {
		if qrFetching {
			// 取码在途：占位盒 + 徽标（hanxi 的 qrLoading 态同款口径，不冻屏）。
			gx.SectionCard(c, "扫码绑定", func() {
				vivaui.Column(c).FillWidth().Items(vivaui.Center).Gap(12).Children(func() {
					vivaui.Column(c.Key("qr-load")).Width(wechatQRSize).Height(wechatQRSize).
						Items(vivaui.Center).Justify(vivaui.Center).Radius(8).
						Background(c.Theme().Muted).Border(1, c.Theme().Border).Children(func() {
						gx.Logo(c, spec.FeatureWechat, 48)
						vivaui.Text(c, "正在向微信请求登录二维码…").Muted().FontSize(c.Theme().Metrics.ScaledText(12))
					})
					gx.Badge(c, "取码中", gx.BadgeNeutral)
					if gx.Button(c.Key("qr-cancel-fetch"), "取消", gx.ButtonInline).Ghost().Clicked() {
						stopQR()
					}
				})
			})
		} else if qrToken != "" {
			gx.SectionCard(c, "扫码绑定", func() {
				label, tone, dim := wxQRPhase(qrState)
				vivaui.Column(c).FillWidth().Items(vivaui.Center).Gap(12).Children(func() {
					frame := vivaui.Column(c.Key("qr-frame")).Shrink(0).Pad(8).Radius(8).
						Background(c.Theme().Card).Border(1, c.Theme().Border).Shadow(gfx.ShadowXS)
					frame.Children(func() {
						if dim {
							st := vivaui.Stack(c.Key("qr-stack")).Size(wechatQRSize, wechatQRSize).Shrink(0)
							st.Children(func() {
								vivaui.Image(c.Key("qr-img"), qrBitmap).Size(wechatQRSize, wechatQRSize).Shrink(0)
								vivaui.Row(c.Key("qr-veil")).Fill().Background(c.Theme().Card.WithAlpha(0.72))
							})
						} else {
							vivaui.Image(c.Key("qr-img"), qrBitmap).Size(wechatQRSize, wechatQRSize).Shrink(0)
						}
					})
					vivaui.Row(c.Key("qr-status")).Gap(8).Items(vivaui.Center).Children(func() {
						gx.Badge(c, label, tone)
						if !wxQRStateTerminal(qrState) {
							vivaui.Text(c, "查询中").Muted().FontSize(c.Theme().Metrics.ScaledText(11))
						}
					})
					// 倒计时读数（hanxi 无有效期提示）：按实测地板值报「预计剩余」，
					// 临期变色；到期判定仍以服务端 expired 词为准，页面不自判。
					if !qrShownAt.IsZero() && !wxQRStateTerminal(qrState) {
						secs := int(time.Since(qrShownAt).Seconds())
						left := max(wxQRLifetimeSec-secs, 0)
						age := vivaui.Text(c, fmt.Sprintf("预计剩余 %d:%02d · 以微信服务端为准，过期自动换码", left/60, left%60)).
							FontSize(c.Theme().Metrics.ScaledText(11))
						if left <= wxQRWarnLeftSec {
							age.Color(c.Theme().WarningColor())
						} else {
							age.Muted()
						}
					}
					vivaui.Wrap(c, qrNote).Width(420).Muted()
					vivaui.Flow(c.Key("qr-acts")).Gap(8).Children(func() {
						switch {
						case qrState == wx.QRStatusConfirmed:
							if gx.Button(c.Key("qr-again"), "继续绑定新账号", gx.ButtonInline).Outline().Clicked() {
								qrRefresh = 0
								stopQR()
								startQR()
							}
							if gx.Button(c.Key("qr-done"), "完成", gx.ButtonInline).Ghost().Clicked() {
								stopQR()
								if selected != "" {
									tabState = wechatTabMsg // 绑定成功去向：直达已选中新账号的消息收发
								}
							}
						case wxQRStateTerminal(qrState):
							if gx.Button(c.Key("qr-retry"), "重新获取二维码", gx.ButtonPrimary).Clicked() {
								qrRefresh = 0
								stopQR()
								startQR()
							}
							if gx.Button(c.Key("qr-close"), "收起", gx.ButtonInline).Ghost().Clicked() {
								stopQR()
							}
						default:
							if gx.Button(c.Key("qr-retry"), "重新获取二维码", gx.ButtonInline).Outline().Clicked() {
								qrRefresh = 0
								stopQR()
								startQR()
							}
							if gx.Button(c.Key("qr-close"), "取消绑定", gx.ButtonInline).Ghost().Clicked() {
								stopQR()
							}
						}
					})
				})
			})
		}

		gx.SectionCard(c, fmt.Sprintf("绑定账号 · %d", len(accounts)), func() {
			if len(accounts) == 0 {
				if qrToken == "" && !qrFetching {
					// 空态主角位：占位卡 + 三步话术 + 取码钮（§5.7 空态给下一步）。
					vivaui.Column(c.Key("wx-empty")).FillWidth().Items(vivaui.Center).Gap(10).Children(func() {
						vivaui.Column(c.Key("wx-empty-hero")).Width(220).Gap(8).Pad(20).Items(vivaui.Center).
							Radius(12).Background(c.Theme().Muted).Children(func() {
							gx.Logo(c, spec.FeatureWechat, 56)
							vivaui.Text(c, "尚未绑定账号").Bold()
							vivaui.Text(c, "还没有可收发的 ClawBot").Muted().FontSize(c.Theme().Metrics.ScaledText(11))
						})
						vivaui.Wrap(c, "三步开通：① 填备注名（留空自动起名）② 点「扫码绑定新账号」取码 ③ 用系统微信扫码并在手机确认。").Width(420).Muted()
					})
				} else {
					vivaui.Wrap(c, "首个账号绑定成功后会出现在这里，并自动开启监听。").Muted()
				}
			}
			for _, a := range accounts {
				drawAccountCard(c, a)
			}
			vivaui.Row(c.Key("bind")).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
				vivaui.TextField(c.Key("bind-remark"), &remark, "新账号备注名", "如：告警通知号").Grow(1)
				if gx.Button(c.Key("bind-qr"), "扫码绑定新账号", gx.ButtonPrimary).Disabled(qrToken != "" || qrFetching).Clicked() {
					qrRefresh = 0
					startQR()
				}
			})
			// 解绑确认闸：连带后果明写（hanxi 删除只有空说明），确认才落刀。
			delOpen := pendingDelID != ""
			if vivaui.AlertDialog(c.Key("wx-del-confirm"), &delOpen, vivaui.AlertDialogSpec{
				Title:         "解绑账号「" + pendingDelName + "」？",
				Description:   "解绑后：该账号监听将停止、本机凭据即刻失效、消息与附件现场一并回收；此操作不可撤销。",
				ActionLabel:   "确认解绑",
				CancelLabel:   "取消",
				ActionVariant: vivaui.ButtonDestructive,
			}) {
				_ = svc.DeleteAccount(pendingDelID)
				if selected == pendingDelID {
					selected = ""
				}
				if renaming == pendingDelID {
					renaming = ""
				}
				stopQR()
				setNotice("ok", "账号已解绑，监听与附件现场已回收。")
				pendingDelID, pendingDelName = "", ""
			}
			if !delOpen {
				pendingDelID, pendingDelName = "", ""
			}
		})
	}

	drawAccountCard = func(c vivaui.C, a wx.AccountView) {
		row := c.Key("acc-" + a.ID)
		card := vivaui.Column(row).FillWidth().Gap(6).Pad(12).Radius(8).
			Background(c.Theme().Card).Border(1, c.Theme().Border).Shadow(gfx.ShadowXS)
		if a.ID == selected {
			card.Border(2, c.Theme().Primary)
		}
		card.Children(func() {
			vivaui.Row(row.Key("head")).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
				if renaming == a.ID {
					vivaui.TextField(row.Key("rename"), &renameVal, "备注名", a.RemarkName).Grow(1)
					if gx.Button(row.Key("rename-save"), "保存", gx.ButtonInline).Clicked() {
						if err := svc.RenameAccount(a.ID, renameVal); err != nil {
							setNotice("err", "重命名失败："+err.Error())
						} else {
							setNotice("ok", "备注名已更新。")
							renaming = ""
						}
					}
					if gx.Button(row.Key("rename-cancel"), "取消", gx.ButtonInline).Ghost().Clicked() {
						renaming = ""
					}
				} else {
					vivaui.Text(row, a.RemarkName).Bold().FontSize(c.Theme().Metrics.ScaledText(16)).Grow(1).Ellipsis()
				}
				if a.ID == selected {
					gx.Badge(c, "当前会话", gx.BadgeAccent)
				}
				mo := menuOpen[a.ID]
				if mo == nil {
					mo = new(bool)
					menuOpen[a.ID] = mo
				}
				more := gx.Button(row.Key("more"), "⋯", gx.ButtonInline).Ghost()
				if more.Clicked() {
					*mo = true
				}
				vivaui.Menu(row.Key("menu"), more, mo, func(m *vivaui.MenuItems) {
					if m.Item("查看会话").Clicked() {
						selected = a.ID
						tabState = wechatTabMsg
					}
					if m.Item("刷新会话").Disabled(busy != "").Clicked() {
						id := a.ID
						runBusy("刷新会话中…", func() (string, string) {
							if _, err := svc.RefreshContextToken(id); err != nil {
								return "err", "刷新失败：" + err.Error()
							}
							return "ok", "已拉取一轮消息并刷新会话令牌。"
						})
					}
					if m.Item("重命名").Clicked() {
						renaming, renameVal = a.ID, a.RemarkName
					}
					if m.Item("删除账号").Destructive().Disabled(pendingDelID != "").Clicked() {
						pendingDelID, pendingDelName = a.ID, a.RemarkName
					}
				})
				if !a.IsListening {
					if gx.Button(row.Key("start"), "启动监听", gx.ButtonInline).Outline().Clicked() {
						if err := svc.StartAccountListener(a.ID); err != nil {
							setNotice("err", err.Error())
						} else {
							setNotice("ok", "监听已启动。")
						}
					}
				} else {
					if gx.Button(row.Key("stop"), "停止监听", gx.ButtonInline).Outline().Clicked() {
						_ = svc.StopAccountListener(a.ID)
						setNotice("ok", "监听已停止。")
					}
				}
			})
			vivaui.Row(row.Key("meta")).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
				if a.IsListening {
					gx.Badge(c, "监听中", gx.BadgeAccent)
				} else {
					gx.Badge(c, "未监听", gx.BadgeNeutral)
				}
				if a.HasContextToken {
					ageText, stale := wxTokenAge(a.ContextTokenUpdatedAt)
					if stale {
						gx.Badge(c, "需续期", gx.BadgeWarning)
					} else {
						gx.Badge(c, "会话已建立", gx.BadgeAccent)
					}
					vivaui.Text(row, "绑定于 "+a.CreatedAt).Muted().FontSize(c.Theme().Metrics.ScaledText(11))
					age := vivaui.Text(row, ageText).FontSize(c.Theme().Metrics.ScaledText(11)).Ellipsis()
					if stale {
						age.Color(c.Theme().WarningColor())
					} else {
						age.Muted()
					}
				} else {
					gx.Badge(c, "待手机端激活", gx.BadgeWarning)
					vivaui.Text(row, "绑定于 "+a.CreatedAt).Muted().FontSize(c.Theme().Metrics.ScaledText(11))
				}
			})
		})
	}

	// ---- 消息收发 ----
	drawMsgTab = func(c vivaui.C, accounts []wx.AccountView) {
		if len(accounts) > 1 {
			vivaui.Row(c.Key("msg-picker")).FillWidth().Gap(6).Items(vivaui.Center).Children(func() {
				vivaui.Text(c, "账号").Muted().FontSize(c.Theme().Metrics.ScaledText(12))
				for _, a := range accounts {
					b := gx.Button(c.Key("pick-"+a.ID), a.RemarkName, gx.ButtonInline)
					if a.ID != selected {
						b.Outline()
					}
					if b.Clicked() {
						selected = a.ID
					}
				}
			})
		}
		vivaui.Wrap(c, "协议限制：绑定后需手机端主动发一条消息建立会话；每下发 10 次或超 24 小时需再主动对话续期，发送被拒时先激活会话再试。").Muted()
		entries := svc.Chat(selected)
		remarkName := ""
		for _, a := range accounts {
			if a.ID == selected {
				remarkName = a.RemarkName
			}
		}
		gx.SectionCard(c, fmt.Sprintf("消息流 · %d（旧→新）", len(entries)), func() {
			if len(entries) == 0 {
				vivaui.Wrap(c, "暂无消息：请手机端先给 ClawBot 发一条消息；也可在「绑定与账号」页该账号的 ⋯ 菜单里点「刷新会话」拉一轮。").Muted()
			}
			bw := float32(c.Bounds().Width) - 320
			bw = min(max(bw, 260), 560)
			for i, e := range entries {
				key := c.Key(fmt.Sprintf("msg-%d", i))
				vivaui.Row(key).FillWidth().Gap(8).Items(vivaui.Start).
					Justify(map[bool]vivaui.Align{true: vivaui.End, false: vivaui.Start}[e.Outgoing]).
					Children(func() {
						bubble := vivaui.Column(key).Gap(2).Width(bw).Pad(8).Radius(8).Border(1, c.Theme().Border)
						if e.Outgoing {
							bubble.Background(c.Theme().Primary.WithAlpha(0.08).Over(c.Theme().Card))
						} else {
							bubble.Background(c.Theme().Card)
						}
						bubble.Children(func() {
							head := map[bool]string{true: "发送", false: "收到"}[e.Outgoing] + " · " + e.Time
							if e.From != "" && !e.Outgoing {
								head += " · 来自 " + e.From
							}
							vivaui.Text(key, head).Muted().FontSize(c.Theme().Metrics.ScaledText(11))
							if e.Text != "" {
								vivaui.Wrap(key, e.Text)
							}
							if e.FileName != "" {
								line := map[int]string{2: "图片", 4: "文件"}[e.Type] + "：" + e.FileName
								if e.SizeText != "" {
									line += " · " + e.SizeText
								}
								vivaui.Wrap(key, line)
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
								vivaui.Flow(key).Gap(6).Children(func() {
									if e.Type == 2 && gx.Button(key.Key("pv"), "预览", gx.ButtonInline).Ghost().Clicked() {
										requestPreview(e.AttachmentID)
									}
									if gx.Button(key.Key("open"), "打开", gx.ButtonInline).Ghost().Disabled(busy != "").Clicked() {
										id := e.AttachmentID
										runBusy("打开附件（含下载）…", func() (string, string) {
											if path, err := svc.OpenInboundFile(id); err != nil {
												return "err", err.Error()
											} else {
												return "ok", "已用系统程序打开：" + path
											}
										})
									}
									if gx.Button(key.Key("save"), "保存到下载", gx.ButtonInline).Ghost().Disabled(busy != "").Clicked() {
										id := e.AttachmentID
										runBusy("保存附件（含下载）…", func() (string, string) {
											if path, err := svc.SaveInboundFile(id); err != nil {
												return "err", err.Error()
											} else {
												return "ok", "已保存：" + path
											}
										})
									}
									if gx.Button(key.Key("reveal"), "定位文件", gx.ButtonInline).Ghost().Clicked() {
										if err := svc.RevealAttachment(e.AttachmentID); err != nil {
											setNotice("err", err.Error())
										}
									}
								})
							}
						})
					})
			}
		})

		gx.SectionCard(c, "发送 · "+remarkName, func() {
			sendText := func() {
				if input == "" || busy != "" {
					return
				}
				text, acc := input, selected
				runBusy("发送文字中…", func() (string, string) {
					if err := svc.SendText(acc, target, text); err != nil {
						return "err", err.Error()
					}
					return "", ""
				})
				// 成功回执不带话术（旧口径：发成即清空提示）；输入框在回执时
				// 若用户已改稿则不清空，避免吃掉新内容。
				input = ""
			}
			vivaui.Column(c.Key("send")).FillWidth().Gap(8).Children(func() {
				field := vivaui.TextField(c.Key("send-text"), &input, "消息内容", "要发送的文字；Enter 直接发").FillWidth()
				if field.Submitted() {
					sendText()
				}
				vivaui.Row(c.Key("send-row")).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
					if gx.Button(c.Key("send-go"), "发送文字", gx.ButtonPrimary).Disabled(input == "" || busy != "").Clicked() {
						sendText()
					}
					vivaui.Text(c, "发送被拒？多半是会话未激活或需续期——先让手机端发一条消息。").Muted().
						FontSize(c.Theme().Metrics.ScaledText(11)).Grow(1).Ellipsis()
				})
				vivaui.Divider(c)
				vivaui.TextField(c.Key("send-attach"), &attach, "附件本地路径", "如 C:\\Users\\me\\Pictures\\shot.png").FillWidth()
				vivaui.Row(c.Key("send-att-row")).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
					if gx.Button(c.Key("send-img"), "发送图片", gx.ButtonInline).Outline().Disabled(attach == "" || busy != "").Clicked() {
						path, acc := attach, selected
						runBusy("发送图片中…", func() (string, string) {
							if err := svc.SendImage(acc, target, path); err != nil {
								return "err", err.Error()
							}
							return "ok", "图片已发送。"
						})
					}
					if gx.Button(c.Key("send-file"), "发送文件", gx.ButtonInline).Outline().Disabled(attach == "" || busy != "").Clicked() {
						path, acc := attach, selected
						runBusy("发送文件中…", func() (string, string) {
							if err := svc.SendFile(acc, target, path); err != nil {
								return "err", err.Error()
							}
							return "ok", "文件已发送。"
						})
					}
				})
				vivaui.TextField(c.Key("send-target"), &target, "目标用户 ID（留空按账号默认回落）", "一般不用填").FillWidth()
			})
		})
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
		// 没账号就没有消息可收发：标签整件缺席（§2.2），并强制回绑定页。
		var tabs []string
		if len(accounts) > 0 {
			tabs = []string{wechatTabBind, wechatTabMsg}
		} else {
			tabState = ""
		}
		shell := gx.PageShell{
			ID:      spec.FeatureWechat,
			Kind:    "网络工具",
			Title:   "微信 ClawBot",
			Summary: "经微信 ClawBot（iLink）网关收发本机微信的消息：扫码绑定、长轮询接收、文字与图片文件推送。凭据与消息只存本机数据根；收发是真实出网动作（腾讯 iLink/CDN 端点恒定直连，不走系统代理），不读取微信本地数据库。",
			Tabs:    tabs,
			Tab:     &tabState,
			Scroll:  func(string) string { return "滚动微信 ClawBot 页" },
		}
		shell.View(c, func(tab string) {
			if busy != "" {
				gx.Badge(c, busy, gx.BadgeNeutral)
			} else if notice != "" {
				line := vivaui.Wrap(c, notice)
				switch noticeKind {
				case "err":
					line.Color(c.Theme().Danger)
				case "ok":
					line.Color(c.Theme().Success)
				default:
					line.Muted()
				}
			}
			if tab == wechatTabMsg {
				drawMsgTab(c, accounts)
				return
			}
			drawBindTab(c, accounts)
		})

	}
}
