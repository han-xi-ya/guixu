package main

// wechat_page.go 是「微信 ClawBot」功能页——IM 工作台形态（设计定案：左 250px
// 账号栏 + 右聊天主视口 + 底部输入条恒在，扫码收进 Modal），不是设置式表单页。
// 协议与网络全在 internal/wechat，本页只翻话并驱动界面态：状态词、尺寸串、
// 时刻串由服务算好（ui-numeric-single-source 口径，页面只做展示性截断）。
//
// 版面不走 gx.PageShell.View：它把正文钉死在外层滚动区里，输入条无法恒底；
// 页头按同款词面自绘（kind 角标 + 标题 + 一句话摘要，iLink 只出现在摘要行），
// 滚动只发生在账号栏与消息流内部。扫码二维码位图与 Wi-Fi 密码页同一手法：
// qrcode 矩阵直画像素，不走 PNG 回环；载荷按跨线契约取 info.ScanContent()。
//
// 六条赢点全保留：故障不静默（轮询连败明说原因）、倒计时读数、刷新入口常在
// （聊天头部 ↻）、话术人话、解绑讲连带（AlertDialog 明写监听停止/凭据失效/
// 不可撤销）、绑定直达（空态大按钮一点即开模态）。

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/skip2/go-qrcode"
	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	vivaui "github.com/vivaui/viva/ui"

	"guixu/internal/ledger"
	"guixu/internal/spec"
	gx "guixu/internal/ui"
	wx "guixu/internal/wechat"
)

// wechatImageAsPNG 把入站图片字节转成剪贴板可收的 PNG：本来就是 PNG 原样直通；
// jpeg/gif 解码后重编码（viva SetClipboardImage 只认 PNG 且有体量闸，超限如实报错）。
func wechatImageAsPNG(data []byte) ([]byte, error) {
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}) {
		return data, nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("图片无法解码（复制支持 png/jpeg/gif）")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		return nil, fmt.Errorf("转 PNG 失败: %w", err)
	}
	return buf.Bytes(), nil
}

// 版面尺寸单源：左栏宽、聊天头部高、宽窄分档（窗口宽）、二维码边长（宽档 260，
// 窄档受 440 高视口限制收小到 180，两档同一枚常量口径）。
const (
	wechatLeftRailWidth = 250
	wechatHeaderHeight  = 44
	wechatWideWindow    = 900 // 与外壳侧栏分档同值：窗口宽 ≥900 走双栏，以下走顶部 chips
	wechatQRSize        = 260
	wechatQRSizeNarrow  = 180
)

var wechatQRSerial atomic.Uint64

// 扫码现场的两个协议口径（对照官方 openclaw-weixin login-qr.ts）：
// 轮询连续网络失败达到上限即明说连不上（官方把网络错误折成 wait 静默续轮，归墟不折）；
// 二维码过期自动换码次数上限（官方 MAX_QR_REFRESH_COUNT=3，超限停止并如实提示）。
const (
	// 轮询连续网络失败上限。
	wxQRFailLimit = 3
	// 二维码过期自动换码上限。
	wxQRRefreshLimit = 3
	// wxQRLifetimeSec 是微信登录码有效期的实测地板值（真机两轮探针：120s 仍在、145s 已过期，
	// 服务端不下发 TTL）。倒计时只作「预计剩余」提示；过期动作一律以服务端 expired 词为准，
	// 页面绝不自判过期。
	wxQRLifetimeSec = 120
	// 预计剩余低于此秒数即临期变色。
	wxQRWarnLeftSec = 30
)

// wechatImageBitmap 把入站图片字节解码成 viva 位图（BGRA 通道序，与软件 logo 同口径）。
// 微信入站图多为 JPEG（合成文件名即 .jpg），png/gif 一并支持；webp/bmp 标准库
// 无解码器，如实报错不静默空白。
func wechatImageBitmap(data []byte) (vivaui.Bitmap, error) {
	var src image.Image
	var err error
	src, err = png.Decode(bytes.NewReader(data))
	if err != nil {
		src, err = jpeg.Decode(bytes.NewReader(data))
	}
	if err != nil {
		src, err = gif.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return vivaui.Bitmap{}, fmt.Errorf("图片格式无法解码（png/jpeg/gif 之外如 webp/bmp 暂不支持预览）")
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

// wechatQRBitmap 把待编码内容画成正方形黑白位图（modal 内大码用）。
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
// 自用的 error）翻成屏面话：模态胶囊文案、色调、二维码是否罩灰。词表之外的值按等待
// 处理（服务是新词的唯一出处，页面只翻话不猜义）。取码中不是服务词，由 qrFetching
// 在调用处盖掉——六档胶囊：取码中/等待扫码/已扫待确认/绑定成功/已过期/出错。
func wxQRPhase(state string) (label string, tone gx.BadgeTone, dim bool) {
	switch state {
	case wx.QRStatusScaned, wx.QRStatusScanedRedirect:
		return "已扫码 · 待手机确认", gx.BadgeWarning, false
	case wx.QRStatusConfirmed:
		return "绑定成功", gx.BadgeAccent, true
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

// wxQRCountdown 把预计剩余秒数翻成 M:SS 读数与临期标记（≤30s 变橙）。
// 纯函数，页面只在非终态调用；到期判定仍以服务端 expired 词为准。
func wxQRCountdown(leftSecs int) (string, bool) {
	left := max(leftSecs, 0)
	return fmt.Sprintf("%d:%02d", left/60, left%60), left <= wxQRWarnLeftSec
}

// wxTokenAge 把服务层的令牌更新时刻翻成新鲜度话（超 24h 提示续期——
// 协议明载每下发 10 次或超 24 小时需再主动对话续期，聊天头部直接提醒）。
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
		return "令牌更新已 " + strconv.Itoa(int(d.Hours())) + " 小时，超 24 小时建议刷新", true
	}
}

// wxClock 是展示性截断：服务层时刻串固定「2006-01-02 15:04:05」，
// 气泡头部只报 时:分；串形不符时原样透出，不猜义。
func wxClock(t string) string {
	if len(t) >= 16 && t[10] == ' ' && t[13] == ':' {
		return t[11:16]
	}
	return t
}

// wxNow 与服务的 nowStr 同形（页面自造的系统胶囊/发送记录用同一时刻格式，
// 保证消息流按串序合并排序成立）。
func wxNow() string { return time.Now().Format("2006-01-02 15:04:05") }

// wechatIsImageName 与服务端受支持图片后缀同表（png/jpg/jpeg/gif/bmp/webp）：
// 附件草稿按扩展名分流 SendImage/SendFile。
func wechatIsImageName(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp":
		return true
	}
	return false
}

// wxPreview 是入站图片预览的异步现场。
type wxPreview struct {
	bitmap    vivaui.Bitmap
	loaded    bool
	fetching  bool // 在途闸：自动预览每帧都会敲，没有它协程风暴
	attempted bool // 自动档只首发一次；失败后的再试必须走手动"重试预览"
	errMsg    string
}

// wxSend 是页面侧的发送记录：服务只在发成后落账，「发送中…/失败原因」
// 这两态由页面持有并渲染成右侧气泡，发成即撤（服务条目接管）、失败留下可重试。
type wxSend struct {
	Acc      string
	Kind     int // 1 文字 2 图片 4 文件（同服务 ChatEntry.Type）
	Text     string
	Path     string
	Name     string
	SizeText string
	State    int // 0 发送中 1 失败
	Err      string
	Time     string
}

// wxNote 是系统胶囊（居中灰底圆角）：绑定成功等事件的落点。
type wxNote struct {
	Time string
	Text string
}

// wxRow 是消息流的一行：聊天条目 / 发送记录 / 系统胶囊三合一，按时刻串合并排序。
type wxRow struct {
	Time  string
	Entry wx.ChatEntry
	Send  *wxSend
	Note  string
}

// wechatPage 画微信 ClawBot 页。svc 生命周期归装配层（随窗口起停），本页只读状态、投意图。
func wechatPage(inv *vivaapp.Invalidator, svc *wx.Service) func(vivaui.C) {
	selected := ""
	var notice, noticeKind string // noticeKind："" 中性 | "ok" 成事 | "err" 坏事
	// 扫码模态现场
	var qrModal bool
	var qrToken, qrState, qrNote, remark string
	var qrBitmap vivaui.Bitmap
	var qrFetching bool                     // 取码在途（后台网络）
	var qrShownAt time.Time                 // 当前码上屏时刻（倒计时读数）
	var qrRefresh int                       // 本轮绑定已自动换码次数
	var pendingDelID, pendingDelName string // 解绑确认闸中的账号
	var qrGen int                           // 代数：旧轮询协程经代数比对自我作废，重新取码/关闭不留尾巴
	var qrCancel context.CancelFunc
	var qrSize int // 本帧档位对应的二维码边长
	// 发送现场
	var input string
	var draftPath, draftName, draftSize string // 附件草稿（选了未发）
	var draftIsImage bool
	// 在途的网络动作名（发送/刷新等是同步出网调用，直接跑在 UI 线程会冻屏；
	// 一律进 goroutine + inv.Post 回收，同一时刻只放行一件——hanxi 的
	// isSending/refreshingToken 闸同款口径，按钮在途禁用、屏上有徽标）。
	var busy string
	// 账号卡次要动作：重命名就地编辑、目标用户头部内联编辑
	var renaming, renameVal string
	var editingTarget bool
	var targetDraft string
	// 会话侧账目（页面生命周期内）：已读位、系统胶囊、发送记录、附件预览缓存
	lastSeen := map[string]int{}
	notes := map[string][]wxNote{}
	var sends []*wxSend
	var pvMu sync.Mutex
	previews := map[string]*wxPreview{}
	// 账号行 ⋯ 菜单的开合位（每账号一个稳定地址，Menu 的 scope 认指针）
	menuOpen := map[string]*bool{}
	// 协议限制提示条：关一次本会话不再出现
	var rulesClosed bool
	// 消息流滚动现场（Follow 贴底：新消息自动到底，用户上翻即脱开，滚回底部重新咬住）
	var chatList vivaui.ListState

	setNotice := func(kind, msg string) { noticeKind, notice = kind, msg }

	// uiPost 把协程回执送回 UI 线程；队列不收留时就地执行并催帧（旧页同口径）。
	uiPost := func(fn func()) {
		if !inv.Post(fn) {
			fn()
			inv.Invalidate()
		}
	}

	// runBusy 把一件同步网络动作挪到后台：label 上屏作在途徽标并闸住其它动作，
	// fn 在协程里跑（只碰 svc，不读界面变量——需要的值在投协程前捕获好），
	// 回执经 uiPost 回 UI 线程。
	runBusy := func(label string, fn func() (kind, msg string)) {
		if busy != "" {
			return
		}
		busy = label
		go func() {
			kind, msg := fn()
			done := func() { busy, noticeKind, notice = "", kind, msg }
			uiPost(done)
		}()
	}

	// resetQR 收摊轮询现场但不关窗（过期自动换码走这条，模态留在屏上续命）。
	resetQR := func() {
		qrGen++
		if qrCancel != nil {
			qrCancel()
			qrCancel = nil
		}
		qrToken, qrBitmap, qrState, qrNote, qrFetching = "", vivaui.Bitmap{}, "", "", false
		qrShownAt = time.Time{}
	}
	stopQR := func() {
		resetQR()
		qrModal = false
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
		qrToken, qrBitmap, qrState, qrNote, qrFetching = token, bm, wx.QRStatusWait, "请用系统微信扫描二维码，并在手机上确认授权。", false
		qrShownAt = time.Now()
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
						qrState, qrNote = res.Status, "绑定成功，正在关闭扫码窗口…"
						// 绑定成功去向：自动选中新账号（按网关回传的 bot 标识对账），
						// 消息流注入系统胶囊，800ms 后自动关窗——「成功即离场」不等手点。
						for _, acc := range svc.Accounts() {
							if res.IlinkBotID != "" && acc.IlinkBotID == res.IlinkBotID {
								selected = acc.ID
								lastSeen[acc.ID] = 0
								notes[acc.ID] = append(notes[acc.ID], wxNote{Time: wxNow(),
									Text: "🎉 绑定成功，请手机端发一条消息激活会话。"})
							}
						}
						closeGen := gen
						go func() {
							time.Sleep(800 * time.Millisecond)
							uiPost(func() {
								if closeGen == qrGen && qrModal {
									stopQR()
								}
							})
						}()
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
										oldGen := qrGen
										resetQR()
										if qrGen == oldGen+1 { // 没被人抢先重开就续上
											startQR()
										}
									}
								}
								uiPost(swap)
							}()
						} else {
							qrState, qrNote = res.Status, "二维码连续过期 "+strconv.Itoa(wxQRRefreshLimit)+" 次，已停止自动换码；请确认手机在线后手动重新获取。"
						}
					case res.Status == wx.QRStatusScaned:
						qrState, qrNote = res.Status, "已扫码，请在手机微信里点确认授权。"
					case res.Status == wx.QRStatusWait:
						qrState, qrNote = res.Status, "请用系统微信扫描二维码，并在手机上确认授权。"
					default:
						// 词表外的新词：如实报词，不猜义、不折成等待。
						qrState, qrNote = res.Status, "微信返回未识别状态「"+res.Status+"」，继续查询中，请留意手机微信端提示。"
					}
				}
				uiPost(apply)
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
		side := qrSize
		if side <= 0 {
			side = wechatQRSize
		}
		go func() {
			info, err := svc.GetLoginQRCode()
			if err != nil {
				fail := func() {
					if gen == qrGen {
						qrFetching = false
						qrState, qrNote = "error", "取二维码失败："+err.Error()+"。可点「重新获取二维码」再试。"
					}
				}
				uiPost(fail)
				return
			}
			bm, err := wechatQRBitmap(info.ScanContent(), side)
			if err != nil {
				fail := func() {
					if gen == qrGen {
						qrFetching = false
						qrState, qrNote = "error", "二维码渲染失败："+err.Error()
					}
				}
				uiPost(fail)
				return
			}
			open := func() { beginQR(info.QRCode, bm, gen) }
			uiPost(open)
		}()
	}

	// openBind 是绑定直达入口（赢点⑥）：左栏钮、chips 行、空态大按钮同走这里。
	openBind := func() {
		if qrModal {
			return
		}
		if qrToken != "" || qrFetching {
			stopQR() // 上一场没清干净：先作废再开窗，不留双协程
		}
		qrModal = true
		qrRefresh = 0
		if strings.TrimSpace(remark) == "" {
			remark = "微信助手 " + strconv.Itoa(len(svc.Accounts())+1)
		}
		startQR()
	}

	requestPreview := func(id string, auto bool) {
		pvMu.Lock()
		pv, ok := previews[id]
		if !ok {
			pv = &wxPreview{}
			previews[id] = pv
		}
		if pv.loaded || pv.bitmap.Width > 0 || pv.fetching {
			pvMu.Unlock()
			return
		}
		// 自动档只认首次：失败后若继续自动重敲，就是每帧一个下载协程的死循环
		// （屏面永远"加载中"）。重试是机主的决定，走手动闸。
		if auto && pv.attempted {
			pvMu.Unlock()
			return
		}
		pv.fetching, pv.attempted, pv.errMsg = true, true, ""
		pvMu.Unlock()
		go func(id string) {
			data, err := svc.PreviewInboundImage(id)
			var bm vivaui.Bitmap
			if err == nil {
				bm, err = wechatImageBitmap(data)
			}
			pvMu.Lock()
			if p := previews[id]; p != nil {
				p.fetching = false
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

	// pickAttachment 走系统真文件框（不是路径输入）：OpenFiles 是阻塞弹窗，
	// 必须在协程里跑，回执回 UI 线程落成草稿卡。
	pickAttachment := func() {
		if busy != "" {
			return
		}
		go func() {
			files, err := vivaapp.OpenFiles(vivaapp.OpenFileOptions{Title: "选择要发送的附件"})
			done := func() {
				if err != nil || len(files) == 0 {
					if err != nil && !errors.Is(err, vivaapp.ErrCanceled) {
						setNotice("err", "选择附件失败："+err.Error())
					}
					return // 取消即无声：不是故障，不占提示位
				}
				path := files[0]
				info, statErr := os.Stat(path)
				if statErr != nil || !info.Mode().IsRegular() {
					setNotice("err", "附件不可读："+path)
					return
				}
				draftPath, draftName = path, filepath.Base(path)
				draftSize, draftIsImage = ledger.SizeText(info.Size()), wechatIsImageName(path)
			}
			uiPost(done)
		}()
	}

	// sendOneInFlight 把一条发送记录推过网络；done 在 UI 线程收尾。
	sendOne := func(rec *wxSend, done func(error)) {
		go func() {
			var err error
			switch rec.Kind {
			case 1:
				err = svc.SendText(rec.Acc, "", rec.Text)
			case 2:
				err = svc.SendImage(rec.Acc, "", rec.Path)
			case 4:
				err = svc.SendFile(rec.Acc, "", rec.Path)
			default:
				err = fmt.Errorf("未知发送类型")
			}
			uiPost(func() { done(err) })
		}()
	}

	// sendNow 按类型分流：文字先发、附件草稿后发；一条在途只放行一组动作。
	// 成功即撤发送记录（服务条目接管气泡）、清输入与草稿；
	// 失败记录留在流里作「⚠️ 失败：原因」气泡，草稿原位保留可重试（赢点①不静默）。
	sendNow := func() {
		if busy != "" {
			return
		}
		text := strings.TrimSpace(input)
		var recs []*wxSend
		if text != "" {
			recs = append(recs, &wxSend{Acc: selected, Kind: 1, Text: text, State: 0, Time: wxNow()})
		}
		if draftPath != "" {
			kind := 4
			if draftIsImage {
				kind = 2
			}
			recs = append(recs, &wxSend{Acc: selected, Kind: kind, Path: draftPath, Name: draftName, SizeText: draftSize, State: 0, Time: wxNow()})
		}
		if len(recs) == 0 {
			return
		}
		sends = append(sends, recs...)
		input = "" // 文本立刻进「发送中」气泡，输入条腾空接着打字
		busy = "发送中…"
		i := 0
		var step func()
		step = func() {
			if i >= len(recs) { // 全部发成
				done := func() {
					busy = ""
					for _, rec := range recs {
						for k, s := range sends {
							if s == rec {
								sends = append(sends[:k], sends[k+1:]...)
								break
							}
						}
						if rec.Kind != 1 && draftPath == rec.Path {
							draftPath, draftName, draftSize, draftIsImage = "", "", "", false
						}
					}
				}
				uiPost(done)
				return
			}
			rec := recs[i]
			i++
			sendOne(rec, func(err error) {
				if err != nil {
					done := func() {
						busy = ""
						rec.State, rec.Err, rec.Time = 1, err.Error(), wxNow()
						// 未出场的后续记录撤回（只重试已失败的这条）。
						for _, rest := range recs[i:] {
							for k, s := range sends {
								if s == rest {
									sends = append(sends[:k], sends[k+1:]...)
									break
								}
							}
						}
						setNotice("err", "发送失败："+err.Error())
					}
					uiPost(done)
					return
				}
				step()
			})
		}
		step()
	}

	// retrySend 重推一条失败记录；草稿类失败沿用同一路径（文件还在本地才发得出）。
	retrySend := func(rec *wxSend) {
		if busy != "" {
			return
		}
		rec.State, rec.Err = 0, ""
		busy = "重发中…"
		sendOne(rec, func(err error) {
			done := func() {
				busy = ""
				if err != nil {
					rec.State, rec.Err, rec.Time = 1, err.Error(), wxNow()
					setNotice("err", "重发失败："+err.Error())
					return
				}
				for k, s := range sends {
					if s == rec {
						sends = append(sends[:k], sends[k+1:]...)
						break
					}
				}
				if rec.Kind != 1 && draftPath == rec.Path {
					draftPath, draftName, draftSize, draftIsImage = "", "", "", false
				}
			}
			uiPost(done)
		})
	}

	dropSend := func(rec *wxSend) {
		for k, s := range sends {
			if s == rec {
				sends = append(sends[:k], sends[k+1:]...)
				return
			}
		}
	}

	// chatRows 把服务条目、发送记录、系统胶囊按时刻串合成一列（旧→新，稳定同序）。
	chatRows := func(acc string) []wxRow {
		entries := svc.Chat(acc)
		rows := make([]wxRow, 0, len(entries)+len(sends)+len(notes[acc]))
		for _, e := range entries {
			rows = append(rows, wxRow{Time: e.Time, Entry: e})
			// 入站图片直接预览：进列即自动拉取解码（fetching 闸防每帧重发），
			// 不再等机主逐条点「预览」。
			if e.Type == 2 && e.AttachmentID != "" {
				requestPreview(e.AttachmentID, true)
			}
		}
		for _, s := range sends {
			if s.Acc == acc {
				rows = append(rows, wxRow{Time: s.Time, Send: s})
			}
		}
		for _, n := range notes[acc] {
			rows = append(rows, wxRow{Time: n.Time, Note: n.Text})
		}
		sort.SliceStable(rows, func(a, b int) bool { return rows[a].Time < rows[b].Time })
		return rows
	}

	// ---- 页头（与 PageShell 同款词面：kind 角标 + 标题 + 一句话摘要） ----
	pageHead := func(c vivaui.C) {
		vivaui.Row(c.Key("wx-head")).FillWidth().Shrink(0).Gap(10).Items(vivaui.Center).Children(func() {
			gx.Logo(c, spec.FeatureWechat, 30)
			vivaui.Text(c, "网络工具").Muted().FontSize(c.Theme().Metrics.ScaledText(11))
			vivaui.Text(c, "微信 ClawBot").Bold().FontSize(c.Theme().Metrics.ScaledText(22))
			// 摘要行单句单行（定案版面）：全文在 README/文档，这里不占消息流的垂直空间。
			vivaui.Text(c, "经微信 ClawBot（iLink）网关收发本机绑定的机器人消息与附件：凭据与消息只存本机，收发是真实出网动作。").
				Muted().FontSize(c.Theme().Metrics.ScaledText(12)).Basis(0).Grow(1).Ellipsis()
		})
	}

	// statusLine 是全局回执行：故障不静默（赢点①）——在途有徽标，成事坏事有色。
	// 单行截断：整段话术在失败气泡里全文直出，这里不许吃消息流的垂直空间。
	statusLine := func(c vivaui.C) {
		if busy != "" {
			gx.Badge(c, busy, gx.BadgeNeutral)
			return
		}
		if notice == "" {
			return
		}
		vivaui.Row(c.Key("wx-status")).FillWidth().Shrink(0).Gap(6).Items(vivaui.Center).Children(func() {
			line := vivaui.Text(c, notice).Basis(0).Grow(1).Ellipsis().FontSize(c.Theme().Metrics.ScaledText(12))
			switch noticeKind {
			case "err":
				line.Color(c.Theme().Danger)
			case "ok":
				line.Color(c.Theme().Success)
			default:
				line.Muted()
			}
			if gx.Button(c.Key("notice-x"), "✕", gx.ButtonInline).Ghost().Clicked() {
				notice, noticeKind = "", ""
			}
		})
	}

	// ---- 左栏：账号卡（点卡即看；监听开关常显；⋯ 收纳次要动作） ----
	listenToggle := func(c vivaui.C, a wx.AccountView, key string) {
		label := "▶ 开始监听"
		if a.IsListening {
			label = "⏸ 停止监听"
		}
		if gx.Button(c.Key(key), label, gx.ButtonInline).Outline().Disabled(busy != "").Clicked() {
			if a.IsListening {
				_ = svc.StopAccountListener(a.ID)
				setNotice("ok", "已停止「"+a.RemarkName+"」的监听；再点 ▶ 即恢复。")
			} else if err := svc.StartAccountListener(a.ID); err != nil {
				setNotice("err", "监听启动失败："+err.Error())
			} else {
				setNotice("ok", "已开始监听；手机端发消息会直接出现在右侧。")
			}
		}
	}

	accountMenu := func(c vivaui.C, a wx.AccountView) {
		mo := menuOpen[a.ID]
		if mo == nil {
			mo = new(bool)
			menuOpen[a.ID] = mo
		}
		more := gx.Button(c.Key("more"), "⋯", gx.ButtonInline).Ghost()
		if more.Clicked() {
			*mo = true
		}
		vivaui.Menu(c.Key("menu"), more, mo, func(m *vivaui.MenuItems) {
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
	}

	// renameStrip 是就地重命名条：宽窄两档同处（chips 档没有账号卡，
	// 重命名必须有个不依赖卡片的落点），保存走服务层 RenameAccount 落账。
	renameStrip := func(c vivaui.C, a wx.AccountView) {
		vivaui.Row(c.Key("wx-rename-strip")).FillWidth().Shrink(0).Gap(6).Items(vivaui.Center).
			Pad(8).Radius(8).Background(c.Theme().Muted).Children(func() {
			vivaui.Text(c, "重命名").Bold().FontSize(c.Theme().Metrics.ScaledText(12))
			vivaui.TextField(c.Key("wx-rename"), &renameVal, "备注名", a.RemarkName).Basis(0).Grow(1)
			if gx.Button(c.Key("rename-save"), "存", gx.ButtonInline).Clicked() {
				if err := svc.RenameAccount(a.ID, renameVal); err != nil {
					setNotice("err", "重命名失败："+err.Error())
				} else {
					setNotice("ok", "备注名已更新。")
					renaming = ""
				}
			}
			if gx.Button(c.Key("rename-cancel"), "取消", gx.ButtonInline).Ghost().Clicked() {
				renaming = ""
			}
		})
	}

	drawAccountCard := func(c vivaui.C, a wx.AccountView, snap []wx.ChatEntry) {
		row := c.Key("acc-" + a.ID)
		unread := len(snap) - lastSeen[a.ID]
		if unread < 0 {
			unread = 0
		}
		id := vivaui.ID(c)
		card := vivaui.Column(row).FillWidth().Gap(4).Pad(10).Radius(8).
			Background(c.Theme().Card).Border(1, c.Theme().Border).Shadow(gfx.ShadowXS)
		if a.ID == selected {
			card = card.Border(2, c.Theme().Primary).Background(c.Theme().Primary.WithAlpha(0.06).Over(c.Theme().Card))
		}
		card = card.Hit(id, "切换到账号 "+a.RemarkName)
		card.Children(func() {
			vivaui.Row(row.Key("head")).FillWidth().Gap(6).Items(vivaui.Center).Children(func() {
				dot := "○"
				if a.IsListening {
					dot = "●"
				}
				dotBox := vivaui.Text(row, dot).FontSize(c.Theme().Metrics.ScaledText(12))
				if a.IsListening {
					dotBox.Color(c.Theme().Success)
				} else {
					dotBox.Muted()
				}
				vivaui.Text(row, a.RemarkName).Bold().FontSize(c.Theme().Metrics.ScaledText(14)).Basis(0).Grow(1).Ellipsis()
				accountMenu(row, a)
			})
			vivaui.Row(row.Key("meta")).FillWidth().Gap(6).Items(vivaui.Center).Children(func() {
				switch {
				case !a.HasContextToken:
					gx.Badge(row, "待激活", gx.BadgeWarning)
				default:
					_, stale := wxTokenAge(a.ContextTokenUpdatedAt)
					if stale {
						gx.Badge(row, "需续期", gx.BadgeWarning)
					} else {
						gx.Badge(row, "已建联", gx.BadgeAccent)
					}
				}
				if unread > 0 {
					gx.Badge(row, strconv.Itoa(unread)+" 条新", gx.BadgeNeutral)
				}
				vivaui.Row(row.Key("sp")).Basis(0).Grow(1)
				if n := len(snap); n > 0 {
					vivaui.Text(row, wxClock(snap[n-1].Time)).Muted().FontSize(c.Theme().Metrics.ScaledText(11))
				}
			})
			vivaui.Row(row.Key("acts")).FillWidth().Gap(6).Items(vivaui.Center).Children(func() {
				listenToggle(row, a, "listen")
			})
		})
		if card.Clicked() && renaming != a.ID {
			if selected != a.ID {
				selected = a.ID
				editingTarget = false
			}
			lastSeen[a.ID] = len(svc.Chat(a.ID))
		}
	}

	leftRail := func(c vivaui.C, accounts []wx.AccountView, snaps map[string][]wx.ChatEntry) {
		vivaui.Column(c.Key("wx-left")).Width(wechatLeftRailWidth).Shrink(0).Pad(10).Gap(8).
			Radius(12).Clip().Border(1, c.Theme().Border).Background(c.Theme().Muted).Children(func() {
			vivaui.Row(c.Key("wx-left-head")).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
				vivaui.Text(c, "绑定账号 · "+strconv.Itoa(len(accounts))).Bold().FontSize(c.Theme().Metrics.ScaledText(14)).Basis(0).Grow(1).Ellipsis()
				// 「扫描」入钮名同时压住验收遍历的真出网点（未点开模态前不触网）。
				if gx.Button(c.Key("wx-bind"), "扫描绑定新账号", gx.ButtonPrimary).Clicked() {
					openBind()
				}
			})
			vivaui.Scroll(c.Key("wx-left-scroll")).FillWidth().Basis(0).Grow(1).ScrollbarLabels("滚动账号列表", "").Children(func() {
				vivaui.Column(c).FillWidth().Gap(8).Children(func() {
					for _, a := range accounts {
						drawAccountCard(c, a, snaps[a.ID])
					}
					if len(accounts) == 0 {
						vivaui.Wrap(c, "还没有绑定账号：点上方「扫描绑定新账号」，用手机微信扫码即可。").Muted().FontSize(c.Theme().Metrics.ScaledText(11))
					}
				})
			})
		})
	}

	// ---- 窄档：顶部横向账号 chips（点 chip 即看） ----
	// 横向滚动区要给确定高度：Scroll 在交叉轴自缩为 0，不给这行就画得着、看不见。
	chipsRow := func(c vivaui.C, accounts []wx.AccountView, snaps map[string][]wx.ChatEntry) {
		vivaui.Scroll(c.Key("wx-chips")).FillWidth().Shrink(0).Height(44).Sideways().ScrollbarLabels("", "横向滚动账号").Children(func() {
			vivaui.Row(c).Gap(6).Items(vivaui.Center).Children(func() {
				vivaui.Text(c, "账号 · "+strconv.Itoa(len(accounts))).Muted().FontSize(c.Theme().Metrics.ScaledText(11))
				for _, a := range accounts {
					label := map[bool]string{true: "● ", false: "○ "}[a.IsListening] + a.RemarkName
					if !a.HasContextToken {
						label += "·待激活"
					}
					if unread := len(snaps[a.ID]) - lastSeen[a.ID]; unread > 0 {
						label += " · " + strconv.Itoa(unread) + "新"
					}
					b := gx.Button(c.Key("chip-"+a.ID), label, gx.ButtonInline)
					if a.ID != selected {
						b.Outline() // 选中枚保持实底，一眼分清当前会话
					}
					if b.Clicked() {
						if selected != a.ID {
							selected = a.ID
							editingTarget = false
						}
						lastSeen[a.ID] = len(svc.Chat(a.ID))
					}
				}
				if gx.Button(c.Key("wx-bind-chip"), "+ 扫描绑定", gx.ButtonPrimary).Clicked() {
					openBind()
				}
			})
		})
	}

	// ---- 右栏：聊天主视口 ----
	chatHead := func(c vivaui.C, a wx.AccountView, wide bool) {
		sz := func(n float32) float32 { return c.Theme().Metrics.ScaledText(n) }
		vivaui.Row(c.Key("wx-chat-head")).FillWidth().Shrink(0).Height(wechatHeaderHeight).
			Items(vivaui.Center).Gap(8).Pad(12).Background(c.Theme().Card).Children(func() {
			vivaui.Text(c, a.RemarkName).Bold().FontSize(sz(16)).Ellipsis()
			if a.IsListening {
				gx.Badge(c, "监听中", gx.BadgeAccent)
			} else {
				gx.Badge(c, "未监听", gx.BadgeNeutral)
			}
			// 窄档（chips 态）没有账号卡：监听开关与 ⋯ 收纳进头部，动作不断供。
			if !wide {
				listenToggle(c, a, "head-listen")
				accountMenu(c.Key("head-menu"), a)
			}
			// 目标用户内联编辑：落账走服务层 SetTargetUserID（留空=按账号默认回落）。
			if editingTarget {
				vivaui.TextField(c.Key("wx-target"), &targetDraft, "目标用户 ID", "留空按账号默认回落").Width(220)
				if gx.Button(c.Key("wx-target-save"), "存", gx.ButtonInline).Clicked() {
					if err := svc.SetTargetUserID(a.ID, targetDraft); err != nil {
						setNotice("err", "目标用户保存失败："+err.Error())
					} else {
						setNotice("ok", "目标用户已落账，发送按此号投递。")
						editingTarget = false
					}
				}
				if gx.Button(c.Key("wx-target-cancel"), "取消", gx.ButtonInline).Ghost().Clicked() {
					editingTarget = false
				}
			} else {
				shown := "目标：默认（按账号回落）"
				if a.TargetUserID != "" {
					shown = "目标：" + a.TargetUserID
				}
				vivaui.Text(c, shown).Muted().FontSize(sz(11)).Basis(0).Grow(1).Ellipsis()
				if gx.Button(c.Key("wx-target-edit"), "✎", gx.ButtonInline).Ghost().Clicked() {
					editingTarget, targetDraft = true, a.TargetUserID
				}
			}
			// 令牌新鲜度（协议明载 10 次/24h 续期口径，服务算串、页面只上色）。
			freshTxt, stale := "未有会话令牌：先让手机端发一条消息", true
			if a.HasContextToken {
				freshTxt, stale = wxTokenAge(a.ContextTokenUpdatedAt)
			}
			freshBox := vivaui.Text(c, freshTxt).FontSize(sz(11)).Ellipsis()
			if stale {
				freshBox.Color(c.Theme().WarningColor())
			} else {
				freshBox.Muted()
			}
			// 刷新入口常在（赢点③）：聊天头部一键拉一轮并续令牌。
			if gx.Button(c.Key("wx-refresh"), "↻", gx.ButtonInline).Ghost().Disabled(busy != "").Clicked() {
				id := a.ID
				runBusy("刷新会话中…", func() (string, string) {
					if _, err := svc.RefreshContextToken(id); err != nil {
						return "err", "刷新失败：" + err.Error()
					}
					return "ok", "已拉取一轮消息并刷新会话令牌。"
				})
			}
		})
	}

	rulesStrip := func(c vivaui.C) {
		if rulesClosed {
			return
		}
		vivaui.Row(c.Key("wx-rules")).FillWidth().Shrink(0).Gap(8).Items(vivaui.Center).
			Pad(8).Radius(8).Background(c.Theme().WarningColor().WithAlpha(0.07)).Children(func() {
			vivaui.Text(c, "⚠️").FontSize(c.Theme().Metrics.ScaledText(12))
			vivaui.Text(c, "协议限制：绑定后需手机端主动发一条消息建立会话；每下发 10 次或超 24 小时需再主动对话续期。发送被拒时先激活会话再试。").
				Basis(0).Grow(1).Ellipsis().Muted().FontSize(c.Theme().Metrics.ScaledText(11))
			if gx.Button(c.Key("wx-rules-x"), "✕", gx.ButtonInline).Ghost().Clicked() {
				rulesClosed = true
			}
		})
	}

	// drawChatRow 画消息流的一行：系统胶囊居中，入站左灰，出站右绿，
	// 发送记录带「发送中…/⚠️ 失败」内联态，附件条目带名·大小与操作行。
	drawChatRow := func(r vivaui.ListRow, cell wxRow) {
		key := r.C.Key("chat-row")
		theme := r.C.Theme()
		sz := func(n float32) float32 { return theme.Metrics.ScaledText(n) }
		if cell.Note != "" {
			vivaui.Row(key).FillWidth().Justify(vivaui.Center).Children(func() {
				vivaui.Row(key.Key("pill")).Gap(6).Items(vivaui.Center).Pad(6).Radius(999).
					Background(theme.Muted).Children(func() {
					vivaui.Text(key, cell.Note).FontSize(sz(11))
				})
			})
			return
		}
		var e wx.ChatEntry
		var s *wxSend
		outgoing := false
		if cell.Send != nil {
			outgoing, s = true, cell.Send
		} else {
			e, outgoing = cell.Entry, cell.Entry.Outgoing
		}
		just := vivaui.Start
		if outgoing {
			just = vivaui.End
		}
		r.Element.FillWidth().Justify(just).Children(func() {
			bubble := vivaui.Column(key).MaxWidthPercent(72).Gap(2).Pad(8).Radius(8)
			if outgoing {
				bubble.Background(theme.Success.WithAlpha(0.12).Over(theme.Card)).
					Border(1, theme.Success.WithAlpha(0.35))
			} else {
				bubble.Background(theme.Card).Border(1, theme.Border)
			}
			bubble.Children(func() {
				switch {
				case s != nil:
					if s.State == 1 {
						bubble.Border(1, theme.Danger)
					}
					vivaui.Text(key, "发送 · "+wxClock(s.Time)).Muted().FontSize(sz(11))
					if s.Kind == 1 {
						vivaui.Wrap(key, s.Text)
					} else {
						line := map[int]string{2: "图片", 4: "文件"}[s.Kind] + "：" + s.Name
						if s.SizeText != "" {
							line += " · " + s.SizeText
						}
						vivaui.Wrap(key, line)
					}
					if s.State == 0 {
						vivaui.Text(key, "发送中…").Muted().FontSize(sz(11))
					} else {
						vivaui.Wrap(key, "⚠️ 失败："+s.Err).Color(theme.Danger).FontSize(sz(11))
						vivaui.Flow(key.Key("retry")).Gap(6).Children(func() {
							if gx.Button(key, "重试", gx.ButtonInline).Ghost().Disabled(busy != "").Clicked() {
								retrySend(s)
							}
							if gx.Button(key.Key("discard"), "丢弃", gx.ButtonInline).Ghost().Clicked() {
								dropSend(s)
							}
						})
					}
				default:
					head := "收到 · " + wxClock(e.Time)
					if outgoing {
						head = "发出 · " + wxClock(e.Time)
					} else if e.From != "" {
						head += " · 来自 " + e.From
					}
					vivaui.Text(key, head).Muted().FontSize(sz(11))
					if e.Text != "" {
						vivaui.Wrap(key, e.Text)
						if gx.Button(key.Key("copy-text"), "复制文字", gx.ButtonInline).Ghost().Clicked() {
							if err := vivaapp.SetClipboardText(e.Text); err != nil {
								setNotice("err", "复制失败："+err.Error())
							} else {
								setNotice("ok", "文字已复制到剪贴板")
							}
						}
					}
					if e.FileName != "" && e.Type != 2 {
						line := "文件：" + e.FileName
						if e.SizeText != "" {
							line += " · " + e.SizeText
						}
						vivaui.Wrap(key, line)
					}
					if e.AttachmentError != "" {
						vivaui.Wrap(key, "附件不可用："+e.AttachmentError).Color(theme.Danger)
					}
					if e.AttachmentID != "" {
						pvMu.Lock()
						pv := previews[e.AttachmentID]
						pvMu.Unlock()
						if e.Type == 2 {
							// 图片卡片：160×160 固定缩略位（加载/失败/成图同一格位，
							// 列表不跳版），成图按原比例内接、圆角裁切；题注一行小字。
							vivaui.Column(key.Key("imgcard")).Gap(4).Children(func() {
								slot := vivaui.Row(key.Key("thumb")).Size(160, 160).Shrink(0).
									Radius(8).Items(vivaui.Center).Justify(vivaui.Center)
								switch {
								case pv != nil && pv.bitmap.Width > 0:
									w, h := float32(pv.bitmap.Width), float32(pv.bitmap.Height)
									side := w
									if h > side {
										side = h
									}
									dw, dh := w, h
									if side > 160 {
										dw, dh = w*160/side, h*160/side
									}
									slot.Children(func() {
										vivaui.Image(key.Key("pv"), pv.bitmap).Size(dw, dh).Radius(8).Shrink(0)
									})
								default:
									slot = slot.Background(theme.Muted).Border(1, theme.Border)
									slot.Children(func() {
										vivaui.Column(key.Key("ph")).Gap(4).Items(vivaui.Center).Children(func() {
											switch {
											case pv == nil || pv.fetching:
												vivaui.Text(key, "图片加载中…").Muted().FontSize(sz(11))
											case pv.errMsg != "":
												vivaui.Text(key, "预览失败").Color(theme.Danger).FontSize(sz(11))
												if gx.Button(key.Key("retry"), "重试", gx.ButtonInline).Ghost().Clicked() {
													requestPreview(e.AttachmentID, false)
												}
											default:
												if gx.Button(key, "预览", gx.ButtonInline).Ghost().Clicked() {
													requestPreview(e.AttachmentID, false)
												}
											}
										})
									})
								}
								cap := e.FileName
								if e.SizeText != "" {
									cap += " · " + e.SizeText
								}
								vivaui.Text(key, cap).Muted().FontSize(sz(11)).Width(160).Ellipsis()
							})
						}
						vivaui.Flow(key.Key("ops")).Gap(6).Children(func() {
							if e.Type == 2 && gx.Button(key.Key("copy-img"), "复制图片", gx.ButtonInline).Ghost().Disabled(busy != "").Clicked() {
								id := e.AttachmentID
								runBusy("复制图片（含下载）…", func() (string, string) {
									data, err := svc.PreviewInboundImage(id)
									if err != nil {
										return "err", err.Error()
									}
									raw, err := wechatImageAsPNG(data)
									if err != nil {
										return "err", err.Error()
									}
									if err := vivaapp.SetClipboardImage(raw); err != nil {
										return "err", err.Error()
									}
									return "ok", "图片已进剪贴板，任何应用 Ctrl+V 即用"
								})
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
				}
			})
		})
	}

	chatPane := func(c vivaui.C, accounts []wx.AccountView) {
		var cur wx.AccountView
		for _, a := range accounts {
			if a.ID == selected {
				cur = a
			}
		}
		if cur.ID == "" {
			// 空态直达（赢点⑥）：右栏居中大按钮一点开模态，不玩捉迷藏。
			vivaui.Column(c.Key("wx-empty")).Basis(0).Grow(1).FillWidth().Items(vivaui.Center).Justify(vivaui.Center).
				Gap(12).Radius(12).Background(c.Theme().Card).Border(1, c.Theme().Border).Children(func() {
				gx.Logo(c, spec.FeatureWechat, 64)
				vivaui.Text(c, "还没有账号").Bold().FontSize(c.Theme().Metrics.ScaledText(18))
				vivaui.Wrap(c, "绑定第一个微信 ClawBot：点下方按钮弹扫码窗，绑定后在手机端发一条消息激活会话，这里就是聊天流。").
					Width(360).Muted()
				if gx.Button(c.Key("wx-bind-hero"), "扫描绑定新账号", gx.ButtonPrimary).Clicked() {
					openBind()
				}
			})
			return
		}
		// 一体化聊天画布：头部白条 + 灰底消息流 + 输入白条，同框圆角裁切（微信的形）。
		vivaui.Column(c.Key("wx-chat")).Basis(0).Grow(1).FillWidth().
			Radius(12).Clip().Border(1, c.Theme().Border).Background(c.Theme().Muted).Children(func() {
			chatHead(c, cur, c.Bounds().Width >= wechatWideWindow)
			vivaui.Column(c.Key("wx-mid")).FillWidth().Basis(0).Grow(1).Pad(10).Gap(8).Children(func() {
				// 重命名条：任一账号触发都要可见（不只当前选中）。
				if renaming != "" {
					for _, a := range accounts {
						if a.ID == renaming {
							renameStrip(c, a)
							break
						}
					}
				}
				rulesStrip(c)
				rows := chatRows(cur.ID)
				vivaui.List(c.Key("wx-stream"), &chatList, len(rows), func(r vivaui.ListRow) {
					r.Element.FillWidth().Pad(2).Children(func() {
						drawChatRow(r, rows[r.Index])
					})
				}).Follow(true).Basis(0).Grow(1).MinHeight(48).ScrollbarLabels("滚动消息流", "")
				if len(rows) == 0 {
					vivaui.Text(c, "会话还空：手机端给 ClawBot 发一条消息，或在右上 ↻ 拉一轮。").Muted().
						FontSize(c.Theme().Metrics.ScaledText(11))
				}
				// 用户上翻不强拉回（交互②）：贴底即记账已读；脱开且有新行时给「N 条新」跳底钮。
				if chatList.AtEnd() {
					lastSeen[cur.ID] = len(rows)
				} else if unseen := len(rows) - lastSeen[cur.ID]; unseen > 0 {
					vivaui.Row(c).FillWidth().Justify(vivaui.Center).Children(func() {
						if gx.Button(c.Key("wx-newmsg"), "↓ "+strconv.Itoa(unseen)+" 条新消息", gx.ButtonInline).Outline().Clicked() {
							chatList.ScrollToEnd()
						}
					})
				}
				// 附件草稿条：选了未发时出现，可 × 移除。
				if draftPath != "" {
					vivaui.Row(c.Key("wx-draft")).FillWidth().Shrink(0).Gap(8).Items(vivaui.Center).
						Pad(8).Radius(8).Background(c.Theme().Card).Border(1, c.Theme().Border).Children(func() {
						vivaui.Text(c, "📎").FontSize(c.Theme().Metrics.ScaledText(13))
						kind := map[bool]string{true: "图片", false: "文件"}[draftIsImage]
						vivaui.Text(c, draftName).Bold().FontSize(c.Theme().Metrics.ScaledText(12)).Basis(0).Grow(1).Ellipsis()
						vivaui.Text(c, kind+" · "+draftSize).Muted().FontSize(c.Theme().Metrics.ScaledText(11))
						if gx.Button(c.Key("wx-draft-x"), "✕", gx.ButtonInline).Ghost().Clicked() {
							draftPath, draftName, draftSize, draftIsImage = "", "", "", false
						}
					})
				}
			})
			// 输入条恒在底部（交互③）：📎 真文件框 + Enter 发送 + 发送钮空文禁用。
			vivaui.Row(c.Key("wx-inputbar")).FillWidth().Shrink(0).Gap(8).Items(vivaui.Center).
				Pad(10).Background(c.Theme().Card).Children(func() {
				if gx.Button(c.Key("wx-attach"), "📎 附件", gx.ButtonInline).Outline().Disabled(busy != "").Clicked() {
					pickAttachment()
				}
				field := vivaui.TextField(c.Key("wx-send-text"), &input, "消息内容", "输入文字，Enter 直接发送").Basis(0).Grow(1)
				if field.Submitted() {
					sendNow()
				}
				if gx.Button(c.Key("wx-send"), "发送", gx.ButtonPrimary).
					Disabled(busy != "" || (strings.TrimSpace(input) == "" && draftPath == "")).Clicked() {
					sendNow()
				}
			})
		})
	}

	// ---- 扫码模态（学 Wi-Fi 分享码的 ui.Modal） ----
	qrDialog := func(c vivaui.C) {
		if !qrModal {
			return
		}
		// 取码失败后 state 已置 error 而 token 仍空：错误态照样要有窗可看。
		mw := float32(380)
		mh := float32(qrSize) + 312
		if bounds := float32(c.Bounds().Height) - 16; mh > bounds {
			mh = max(bounds, 320)
		}
		if w := float32(c.Bounds().Width) - 16; mw > w {
			mw = w
		}
		label, tone, dim := wxQRPhase(qrState)
		if qrFetching {
			label, tone, dim = "取码中", gx.BadgeNeutral, false
		}
		closed := vivaui.Modal(c.Key("wx-qr-modal"), &qrModal, "扫描绑定微信 ClawBot", vivaui.ModalSpec{
			Description: "用手机微信扫二维码并确认授权；窗口内进度实时刷新。",
			Width:       mw,
			Height:      mh,
		}, func() {
			vivaui.Column(c).FillWidth().Items(vivaui.Center).Gap(8).Children(func() {
				vivaui.TextField(c.Key("qr-remark"), &remark, "机器人备注名", "如：告警通知号").FillWidth()
				box := vivaui.Column(c.Key("qr-box")).Width(float32(qrSize)).Height(float32(qrSize)).
					Items(vivaui.Center).Justify(vivaui.Center).Radius(8).
					Background(c.Theme().Card).Border(1, c.Theme().Border)
				box.Children(func() {
					switch {
					case qrFetching:
						gx.Logo(c, spec.FeatureWechat, 44)
						vivaui.Text(c, "正在向微信请求登录二维码…").Muted().FontSize(c.Theme().Metrics.ScaledText(11))
					case qrToken == "":
						vivaui.Text(c, "二维码没取到").Bold()
					case dim:
						st := vivaui.Stack(c.Key("qr-stack")).Size(float32(qrSize), float32(qrSize)).Shrink(0)
						st.Children(func() {
							vivaui.Image(c.Key("qr-img"), qrBitmap).Size(float32(qrSize), float32(qrSize)).Shrink(0)
							vivaui.Row(c.Key("qr-veil")).Fill().Background(c.Theme().Card.WithAlpha(0.72))
						})
					default:
						vivaui.Image(c.Key("qr-img"), qrBitmap).Size(float32(qrSize), float32(qrSize)).Shrink(0)
					}
				})
				vivaui.Row(c.Key("qr-status")).Gap(8).Items(vivaui.Center).Children(func() {
					gx.Badge(c, label, tone)
					if !qrFetching && qrToken != "" && !wxQRStateTerminal(qrState) {
						vivaui.Text(c, "查询中").Muted().FontSize(c.Theme().Metrics.ScaledText(11))
					}
				})
				// 倒计时 M:SS（赢点②）：≤30s 变橙；到期判定以服务端 expired 词为准。
				if !qrShownAt.IsZero() && !wxQRStateTerminal(qrState) {
					readout, warn := wxQRCountdown(wxQRLifetimeSec - int(time.Since(qrShownAt).Seconds()))
					cd := vivaui.Text(c, "预计剩余 "+readout+" · 过期自动换码").FontSize(c.Theme().Metrics.ScaledText(11))
					if warn {
						cd.Color(c.Theme().WarningColor())
					} else {
						cd.Muted()
					}
				}
				vivaui.Wrap(c, qrNote).Width(mw - 64).Muted().FontSize(c.Theme().Metrics.ScaledText(11))
			})
		}, func() {
			switch {
			case qrState == wx.QRStatusConfirmed:
				if gx.Button(c.Key("qr-done"), "完成", gx.ButtonPrimary).Clicked() {
					stopQR()
				}
			case qrState == "error" || wxQRStateTerminal(qrState):
				if gx.Button(c.Key("qr-retry"), "重新获取二维码", gx.ButtonPrimary).Clicked() {
					oldGen := qrGen
					stopQR()
					if qrGen == oldGen+1 {
						qrModal = true
						qrRefresh = 0
						startQR()
					}
				}
				if gx.Button(c.Key("qr-close"), "关闭", gx.ButtonInline).Ghost().Clicked() {
					stopQR()
				}
			default:
				if gx.Button(c.Key("qr-retry"), "重新获取二维码", gx.ButtonInline).Outline().Clicked() {
					oldGen := qrGen
					stopQR()
					if qrGen == oldGen+1 {
						qrModal = true
						qrRefresh = 0
						startQR()
					}
				}
				if gx.Button(c.Key("qr-cancel"), "取消", gx.ButtonInline).Ghost().Clicked() {
					stopQR()
				}
			}
		})
		if closed || !qrModal {
			stopQR() // ✕/Esc/点暗处关窗：轮询协程不留尾巴（代数作废）
		}
	}

	// 解绑确认闸：连带后果明写（hanxi 删除只有空说明），确认才落刀（赢点⑤）。
	delGate := func(c vivaui.C) {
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
			delete(lastSeen, pendingDelID)
			delete(notes, pendingDelID)
			delete(menuOpen, pendingDelID)
			kept := sends[:0]
			for _, s := range sends {
				if s.Acc != pendingDelID {
					kept = append(kept, s)
				}
			}
			sends = kept
			if editingTarget && selected == "" {
				editingTarget = false
			}
			setNotice("ok", "账号已解绑，监听与附件现场已回收。")
			pendingDelID, pendingDelName = "", ""
		}
		if !delOpen {
			pendingDelID, pendingDelName = "", ""
		}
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
				editingTarget = false
			}
		}
		if selected == "" && len(accounts) > 0 {
			selected = accounts[0].ID
			editingTarget = false
		}
		wide := c.Bounds().Width >= wechatWideWindow
		qrSize = wechatQRSizeNarrow
		if wide {
			qrSize = wechatQRSize
		}
		// 每帧快照各账号聊天流：未读数与最后时刻同源一处取数。
		snaps := make(map[string][]wx.ChatEntry, len(accounts))
		for _, a := range accounts {
			snaps[a.ID] = svc.Chat(a.ID)
		}
		if selected != "" {
			if _, seen := lastSeen[selected]; !seen {
				lastSeen[selected] = len(snaps[selected])
			}
		}
		vivaui.Column(c).Fill().Gap(10).Children(func() {
			pageHead(c)
			statusLine(c)
			if wide {
				vivaui.Row(c.Key("wx-body")).FillWidth().Basis(0).Grow(1).Gap(10).Children(func() {
					leftRail(c, accounts, snaps)
					chatPane(c, accounts)
				})
			} else {
				vivaui.Column(c.Key("wx-body")).FillWidth().Basis(0).Grow(1).Gap(8).Children(func() {
					chipsRow(c, accounts, snaps)
					chatPane(c, accounts)
				})
			}
		})
		qrDialog(c)
		delGate(c)
	}
}
