package main

// 局域网快传页：本机起 HTTP 传输站，同网段设备扫码/输地址互传文件与文本便签。
// 引擎在 internal/fileshare（数值、URL、日志文案全部后端算好，本页只搬运）。
// 版面是动作优先的双栏工作台：左接入卡（启动/大码/地址/徽章）、右快速分享卡+传输日志，
// 高级设置折叠在页底；窄档单列滚动。页头按 PageShell 同款词面自绘（满高双栏不进外层滚动区）。

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/skip2/go-qrcode"
	vivaapp "github.com/vivaui/viva/app"
	vivaui "github.com/vivaui/viva/ui"
	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/lanneighbor"
	"guixu/internal/platform/windows/procexec"
	"guixu/internal/spec"
	gx "guixu/internal/ui"

	fsx "guixu/internal/fileshare"
)

const (
	// fileshareEventLimit 界面日志只回显最近这么多条（引擎侧另有环形账）。
	fileshareEventLimit = 80
	// fileshareWideWindow 双栏断点：低于此宽度改单列。
	fileshareWideWindow = 900
	// fileshareQRSize 接入卡大码边长（一臂之内手机可扫）。
	fileshareQRSize = 260
	// fileshareDropRetries 重名防撞的重投上限（被抢注就换下一个名字）。
	fileshareDropRetries = 64
)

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

// fileshareQRBitmap 把访问 URL 画成指定边长的黑白二维码位图。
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

// fileshareEventBadge 把引擎事件类别收成日志徽章（标签+色调）；未知类别也给中性落点，
// 日志不许出现没名字的动静。
func fileshareEventBadge(kind string) (string, gx.BadgeTone) {
	switch kind {
	case "start":
		return "启动", gx.BadgeAccent
	case "stop":
		return "停止", gx.BadgeNeutral
	case "download":
		return "下载", gx.BadgeNeutral
	case "upload":
		return "上传", gx.BadgeAccent
	case "note":
		return "便签", gx.BadgeNeutral
	case "deny", "reject":
		return "拒绝", gx.BadgeDanger
	case "error":
		return "异常", gx.BadgeDanger
	case "local":
		return "放入", gx.BadgeAccent
	case "fail":
		return "失败", gx.BadgeDanger
	default:
		return "动静", gx.BadgeNeutral
	}
}

// fileshareBaseName 从源路径收出可落盘的文件名：只取最后一段；空名、"."、".." 一律拒。
func fileshareBaseName(src string) (string, error) {
	base := filepath.Base(filepath.Clean(src))
	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		return "", fmt.Errorf("文件名无效：%q", src)
	}
	return base, nil
}

// fileshareSplitExt 拆主名与扩展名；点开头的裸隐藏名（".env"）整体留作主名，
// 免得生成「" (2).env"」这种带前导空格的怪名字。
func fileshareSplitExt(base string) (string, string) {
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		return base, ""
	}
	return stem, ext
}

// fileshareUniqueName 重名递增定名：先试原名，被占则主名尾插 " (2)"、" (3)"……
func fileshareUniqueName(base string, taken func(string) bool) (string, error) {
	if !taken(base) {
		return base, nil
	}
	stem, ext := fileshareSplitExt(base)
	for n := 2; n <= fileshareDropRetries+1; n++ {
		cand := fmt.Sprintf("%s (%d)%s", stem, n, ext)
		if !taken(cand) {
			return cand, nil
		}
	}
	return "", fmt.Errorf("同名文件过多（%s 及其递增名都已占用）", base)
}

// fileshareCopyFile 流式复制（不把整包吃进内存）；O_EXCL 让落盘本身也防撞名，
// 撞名回 os.ErrExist 交回上层换名重投，绝不覆写已有文件。
func fileshareCopyFile(src, dst string) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(dst)
		return 0, err
	}
	return n, nil
}

// fileshareDropOutcome 一件文件扔进分享区的结局：成功带落盘名与体积，失败带逐件话术。
type fileshareDropOutcome struct {
	Name string
	Size int64
	Text string // 成功时的日志话术（「本机放入 … · …」，体积走全站 SizeText 口径）
	Err  error
}

// fileshareDropOne 扔一件：base 名清洗 → 拒目录/特殊条目 → 重名递增定名 → 复制。
// stat/copy 注入以便表驱动测试；话术逐件明说（磁盘满/无权限原样带上），不折整体成功。
func fileshareDropOne(shareDir, src string, stat func(string) (os.FileInfo, error), copyFn func(string, string) (int64, error)) fileshareDropOutcome {
	fail := func(err error) fileshareDropOutcome { return fileshareDropOutcome{Err: err} }
	if strings.TrimSpace(shareDir) == "" {
		return fail(errors.New("请先在高级设置里填写分享根目录"))
	}
	base, err := fileshareBaseName(src)
	if err != nil {
		return fail(err)
	}
	fi, err := stat(src)
	if err != nil {
		return fail(fmt.Errorf("放入「%s」失败：读取源文件失败：%v", base, err))
	}
	if !fi.Mode().IsRegular() {
		return fail(fmt.Errorf("「%s」不是普通文件：目录和特殊条目不接，请逐个扔文件", base))
	}
	taken := func(name string) bool {
		_, err := stat(filepath.Join(shareDir, name))
		return err == nil
	}
	for range fileshareDropRetries {
		name, err := fileshareUniqueName(base, taken)
		if err != nil {
			return fail(err)
		}
		n, err := copyFn(src, filepath.Join(shareDir, name))
		if err == nil {
			return fileshareDropOutcome{
				Name: name,
				Size: n,
				Text: "本机放入 " + name + " · " + ledger.SizeText(n),
			}
		}
		if errors.Is(err, os.ErrExist) {
			continue // 定名到落盘之间被人抢注，换下一个递增名再来
		}
		return fail(fmt.Errorf("放入「%s」失败：%v", name, err))
	}
	return fail(fmt.Errorf("放入「%s」失败：同名文件过多", base))
}

func newFileshareView(inv *vivaapp.Invalidator) func(vivaui.C) {
	srv := getFileshareServer()
	queue := &fileshareEventQueue{}
	wake := func() {
		if !inv.Post(func() {}) {
			inv.Invalidate()
		}
	}
	uiPost := func(fn func()) {
		if !inv.Post(fn) {
			fn()
			inv.Invalidate()
		}
	}
	srv.SetOnEvent(func(e fsx.Event) { queue.publish(e); wake() })

	portText := strconv.Itoa(fsx.DefaultPort)
	shareDir, inboxDir := func() (string, string) {
		cfg := srv.Config()
		return cfg.ShareDir, cfg.InboxDir
	}()
	var notice, noticeKind, copyMessage, hint string
	var events []fsx.Event
	var qrURL string
	var qrBitmap vivaui.Bitmap
	var qrErr string
	var dropped []fileshareDropEntry // 本次会话已扔进分享区的文件（新在前）
	var dropping, pickingDir bool
	advanced := false
	var logList vivaui.ListState

	merge := func() {
		if fresh := queue.take(); len(fresh) > 0 {
			events = append(events, fresh...)
			if len(events) > fileshareEventLimit {
				events = events[len(events)-fileshareEventLimit:]
			}
		}
	}
	setNotice := func(kind, text string) { noticeKind, notice = kind, text }

	// ---- 动作（启停口径沿用现页：端口/目录先验后动，失败原样上屏） ----

	startStation := func() {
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
			setNotice("err", err.Error())
			return
		}
		hosts, why := fileshareHostHints()
		hint = why
		srv.SetConfig(fsx.Config{Port: port, ShareDir: shareDir, InboxDir: inboxDir, HostHints: hosts})
		if err := srv.Start(); err != nil {
			setNotice("err", err.Error())
		}
	}
	stopStation := func() {
		if err := srv.Stop(); err != nil {
			setNotice("err", "停止失败："+err.Error())
		} else {
			notice, copyMessage, hint = "", "", ""
		}
	}
	refreshHints := func() {
		hosts, why := fileshareHostHints()
		hint = why
		if len(hosts) > 0 {
			srv.SetHostHints(hosts)
		}
	}

	// browseDir 走系统真目录框（OpenDirectory 是阻塞弹窗，必须在协程里跑）。
	browseDir := func(current string, apply func(string)) {
		if pickingDir {
			return
		}
		pickingDir = true
		go func() {
			dir, err := vivaapp.OpenDirectory(vivaapp.OpenDirectoryOptions{Title: "选择目录", InitialDirectory: current})
			uiPost(func() {
				pickingDir = false
				if err != nil {
					if !errors.Is(err, vivaapp.ErrCanceled) {
						setNotice("err", "打开目录选择框失败："+err.Error())
					}
					return // 取消即无声：不是故障，不占提示位
				}
				if strings.TrimSpace(dir) != "" {
					apply(dir)
				}
			})
		}()
	}

	// dropFiles 快速分享：多选协程化（弹窗与复制都不冻 UI），逐件成败如实记账。
	dropFiles := func() {
		if dropping {
			return
		}
		dropping = true
		root := shareDir
		go func() {
			files, err := vivaapp.OpenFiles(vivaapp.OpenFileOptions{Title: "选择文件扔进分享区", AllowMultiple: true})
			outs := make([]fileshareDropOutcome, 0, len(files))
			if err == nil {
				for _, path := range files {
					outs = append(outs, fileshareDropOne(root, path, os.Stat, fileshareCopyFile))
				}
			}
			uiPost(func() {
				dropping = false
				if err != nil {
					if !errors.Is(err, vivaapp.ErrCanceled) {
						setNotice("err", "打开文件选择框失败："+err.Error())
					}
					return // 取消即无声
				}
				ok, bad := 0, 0
				for _, o := range outs {
					if o.Err != nil {
						bad++
						queue.publish(fsx.Event{At: time.Now(), Kind: "fail", Text: o.Err.Error()})
						continue
					}
					ok++
					dropped = append([]fileshareDropEntry{{Name: o.Name, Size: ledger.SizeText(o.Size)}}, dropped...)
					queue.publish(fsx.Event{At: time.Now(), Kind: "local", Text: o.Text})
				}
				switch {
				case ok > 0 && bad == 0:
					setNotice("ok", "已放入 "+strconv.Itoa(ok)+" 件，传输站开着就能下载")
				case ok == 0 && bad > 0:
					setNotice("err", strconv.Itoa(bad)+" 件全部失败，逐件原因见传输日志")
				case bad > 0:
					setNotice("err", strconv.Itoa(ok)+" 件成功、"+strconv.Itoa(bad)+" 件失败，失败逐件原因见传输日志")
				}
				wake()
			})
		}()
	}

	openShareFolder := func() {
		root := shareDir
		if strings.TrimSpace(root) == "" {
			setNotice("err", "请先在高级设置里填写分享根目录")
			return
		}
		go func() {
			err := procexec.OpenDirectory(root)
			uiPost(func() {
				if err != nil {
					setNotice("err", "打开分享文件夹失败："+err.Error())
				}
			})
		}()
	}

	// ---- 版面 ----

	pageHead := func(c vivaui.C) {
		vivaui.Row(c.Key("fs-head")).FillWidth().Shrink(0).Gap(10).Items(vivaui.Center).Children(func() {
			gx.Logo(c, spec.FeatureFileshare, 30)
			vivaui.Text(c, "网络工具").Muted().FontSize(c.Theme().Metrics.ScaledText(11))
			vivaui.Text(c, "局域网快传").Bold().FontSize(c.Theme().Metrics.ScaledText(22))
			vivaui.Text(c, "本机起一个传输站，同网段手机/电脑扫码即可互传文件与文本；令牌即钥匙，用完请停止。").
				Muted().FontSize(c.Theme().Metrics.ScaledText(12)).Basis(0).Grow(1).Ellipsis()
		})
	}

	statusLine := func(c vivaui.C) {
		if notice == "" && copyMessage == "" {
			return
		}
		vivaui.Row(c.Key("fs-status")).FillWidth().Shrink(0).Gap(6).Items(vivaui.Center).Children(func() {
			if copyMessage != "" {
				vivaui.Text(c, copyMessage).Muted().FontSize(c.Theme().Metrics.ScaledText(12))
			}
			if notice == "" {
				return
			}
			line := vivaui.Text(c, notice).Basis(0).Grow(1).Ellipsis().FontSize(c.Theme().Metrics.ScaledText(12))
			switch noticeKind {
			case "err":
				line.Color(c.Theme().Danger)
			case "ok":
				line.Color(c.Theme().Success)
			default:
				line.Muted()
			}
			if vivaui.Button(c.Key("fs-notice-x"), "✕").Ghost().Small().Clicked() {
				notice, noticeKind = "", ""
			}
		})
	}

	// 左·接入卡（英雄位）：未启动是大钮，已启动是 260px 大码+地址+徽章+控制。
	accessCard := func(c vivaui.C, st fsx.Status, wide bool) {
		card := gx.Card(c.Key("fs-access"))
		if wide {
			card = card.Basis(0).Grow(1)
		}
		card.Children(func() {
			vivaui.Text(c, "接入").Bold().FontSize(c.Theme().Metrics.ScaledText(17))
			body := func() {
				if !st.Running {
					vivaui.Column(c.Key("fs-idle")).FillWidth().Gap(10).Items(vivaui.Center).Pad(18).Children(func() {
						if gx.Button(c.Key("fileshare-start"), "启动传输站", gx.ButtonPrimary).Width(220).Height(46).Clicked() {
							startStation()
						}
						vivaui.Wrap(c, "默认端口 "+strconv.Itoa(fsx.DefaultPort)+"，改端口/目录在下方高级设置；启动后二维码与地址自动出现在这里。").
							Muted().FontSize(c.Theme().Metrics.ScaledText(12))
					})
					return
				}
				vivaui.Row(c.Key("fs-qr")).FillWidth().Shrink(0).Justify(vivaui.Center).Children(func() {
					if qrErr != "" {
						networkEmptyPanel(c, "二维码渲染失败", qrErr)
					} else if qrBitmap.Width > 0 {
						vivaui.Image(c.Key("fileshare-qr"), qrBitmap).Size(fileshareQRSize, fileshareQRSize).Shrink(0)
					}
				})
				for i, u := range st.URLs {
					vivaui.Row(c.KeyInt(i)).FillWidth().Shrink(0).Gap(8).Items(vivaui.Center).Children(func() {
						vivaui.Text(c.KeyInt(i).Key("u"), u).Mono().FontSize(13).Basis(0).Grow(1).Ellipsis()
						if vivaui.Button(c.KeyInt(i).Key("copy"), "复制").Outline().Small().Clicked() {
							if err := vivaui.SetClipboardText(u); err != nil {
								copyMessage = "复制失败：" + err.Error()
							} else {
								copyMessage = "访问地址已复制"
							}
						}
					})
				}
				vivaui.Row(c.Key("fs-badge")).FillWidth().Shrink(0).Gap(8).Items(vivaui.Center).Children(func() {
					gx.Badge(c, "运行中 · 端口 "+strconv.Itoa(st.Port), gx.BadgeAccent).Shrink(0)
					gx.Badge(c, fmt.Sprintf("传进%d 传出%d", st.Uploads, st.Downloads), gx.BadgeNeutral).Shrink(0)
					vivaui.Text(c, fmt.Sprintf("便签 %d 条 · 上行 %s · 下行 %s · 启动于 %s",
						st.Notes, st.BytesUpText, st.BytesDownText, st.StartedAt.Format("15:04:05"))).
						Muted().FontSize(c.Theme().Metrics.ScaledText(12)).Basis(0).Grow(1).Ellipsis()
				})
				if len(st.URLs) > 1 {
					vivaui.Wrap(c, "多网卡时二维码只对应第一个地址，上面列表可逐个复制换用。").Muted().FontSize(c.Theme().Metrics.ScaledText(12))
				}
				if hint != "" {
					vivaui.Wrap(c, hint).Color(c.Theme().WarningColor()).FontSize(c.Theme().Metrics.ScaledText(12))
				}
				vivaui.Row(c.Key("fs-control")).FillWidth().Shrink(0).Gap(8).Items(vivaui.Center).Children(func() {
					if vivaui.Button(c.Key("fileshare-stop"), "停止传输站").Clicked() {
						stopStation()
					}
					if vivaui.Button(c.Key("fileshare-refresh"), "刷新网卡").Outline().Small().Clicked() {
						refreshHints()
					}
				})
			}
			if wide {
				vivaui.Scroll(c.Key("fs-access-scroll")).FillWidth().Basis(0).Grow(1).MinHeight(80).
					ScrollbarLabels("滚动接入卡", "").Children(body)
			} else {
				vivaui.Column(c.Key("fs-access-body")).FillWidth().Gap(8).Children(body)
			}
		})
	}

	// 右·快速分享卡：扔文件按钮不依赖运行态——先扔后开站也成立。
	shareCard := func(c vivaui.C) {
		gx.Card(c.Key("fs-share")).FillWidth().Shrink(0).Children(func() {
			vivaui.Text(c, "快速分享").Bold().FontSize(c.Theme().Metrics.ScaledText(17))
			label := "选择文件扔进分享区…"
			if dropping {
				label = "正在放入分享区…"
			}
			if gx.Button(c.Key("fs-drop"), label, gx.ButtonPrimary).Disabled(dropping).FillWidth().Clicked() {
				dropFiles()
			}
			if len(dropped) == 0 {
				vivaui.Wrap(c, "扔进来的文件，手机扫码即可下载。").Muted().FontSize(c.Theme().Metrics.ScaledText(12))
			} else {
				vivaui.Text(c, "本次已扔 · "+strconv.Itoa(len(dropped))+" 件").Muted().FontSize(c.Theme().Metrics.ScaledText(12))
				vivaui.Column(c.Key("fs-dropped")).FillWidth().Gap(2).Children(func() {
					for i, d := range dropped {
						if i >= 6 {
							vivaui.Text(c, "……还有 "+strconv.Itoa(len(dropped)-i)+" 件，明细见传输日志").Muted().FontSize(c.Theme().Metrics.ScaledText(11))
							break
						}
						vivaui.Row(c.KeyInt(i)).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
							vivaui.Text(c.KeyInt(i).Key("n"), d.Name).FontSize(c.Theme().Metrics.ScaledText(12)).Basis(0).Grow(1).Ellipsis()
							vivaui.Text(c.KeyInt(i).Key("s"), d.Size).Muted().FontSize(c.Theme().Metrics.ScaledText(11))
						})
					}
				})
			}
			if vivaui.Button(c.Key("fs-open-dir"), "打开分享文件夹").Outline().Small().Clicked() {
				openShareFolder()
			}
		})
	}

	// 右·传输日志卡：Event 流带类型徽章，贴底跟随（微信页同款 Follow 手法）。
	logCard := func(c vivaui.C, wide bool) {
		card := gx.Card(c.Key("fs-log")).FillWidth()
		if wide {
			card = card.Basis(0).Grow(1)
		} else {
			card = card.Height(280)
		}
		card.Children(func() {
			vivaui.Row(c.Key("fs-log-head")).FillWidth().Shrink(0).Gap(8).Items(vivaui.Center).Children(func() {
				vivaui.Text(c, fmt.Sprintf("传输日志 · %d", len(events))).Bold().FontSize(c.Theme().Metrics.ScaledText(17)).Basis(0).Grow(1)
				if len(events) > 0 && vivaui.Button(c.Key("fileshare-clear-log"), "清空日志").Outline().Small().Clicked() {
					events = nil
				}
			})
			if len(events) == 0 {
				networkEmptyPanel(c, "暂无传输动静", "启动后每一次下载、上传、便签与拒绝访问都会记在这里。")
				return
			}
			vivaui.List(c.Key("fs-log-list"), &logList, len(events), func(r vivaui.ListRow) {
				e := events[r.Index]
				label, tone := fileshareEventBadge(e.Kind)
				r.Element.FillWidth().PadY(2).Gap(6).Items(vivaui.Center).Children(func() {
					gx.Badge(r.C, label, tone).Shrink(0)
					vivaui.Text(r.C, e.At.Format("15:04:05")).Mono().FontSize(r.C.Theme().Metrics.ScaledText(11)).Muted().Shrink(0)
					vivaui.Wrap(r.C, e.Text).FontSize(r.C.Theme().Metrics.ScaledText(12)).Basis(0).Grow(1)
				})
			}).Follow(true).FillWidth().Basis(0).Grow(1).MinHeight(48).ScrollbarLabels("滚动传输日志", "")
		})
	}

	// 页底·高级设置折叠卡：默认收起；运行中端口/目录禁用沿用现口径「先停止再改」。
	advancedCard := func(c vivaui.C, st fsx.Status) {
		gx.Card(c.Key("fs-adv")).FillWidth().Shrink(0).Children(func() {
			vivaui.Row(c.Key("fs-adv-head")).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
				arrow := "▸"
				if advanced {
					arrow = "▾"
				}
				if gx.Button(c.Key("fs-adv-toggle"), arrow+" 高级设置", gx.ButtonInline).Ghost().Clicked() {
					advanced = !advanced
				}
				tip := "端口 · 分享根目录 · 收件夹"
				if st.Running {
					tip = "运行中：先停止再改端口/目录"
				}
				vivaui.Text(c, tip).Muted().FontSize(c.Theme().Metrics.ScaledText(11)).Basis(0).Grow(1).Ellipsis()
			})
			if !advanced {
				return
			}
			vivaui.Row(c.Key("fs-adv-fields")).FillWidth().Gap(10).Items(vivaui.End).Children(func() {
				vivaui.Column(c.Key("fs-adv-port")).Shrink(0).Gap(4).Children(func() {
					vivaui.Text(c, "监听端口").Bold().FontSize(c.Theme().Metrics.ScaledText(12))
					vivaui.TextField(c.Key("fileshare-port"), &portText, "端口", "1-65535").Width(110).Disabled(st.Running)
				})
				vivaui.Column(c.Key("fs-adv-share")).Basis(0).Grow(1).Gap(4).Children(func() {
					vivaui.Text(c, "分享根目录 · 访客可见的全部文件").Bold().FontSize(c.Theme().Metrics.ScaledText(12))
					vivaui.Row(c).FillWidth().Gap(6).Items(vivaui.Center).Children(func() {
						vivaui.TextField(c.Key("fileshare-share"), &shareDir, "分享根目录",
							filepath.Join(dataroot.Root(), spec.FeatureFileshare)).Basis(0).Grow(1).Disabled(st.Running)
						if vivaui.Button(c.Key("fs-share-browse"), "浏览…").Outline().Small().Disabled(st.Running).Clicked() {
							browseDir(shareDir, func(d string) { shareDir = d })
						}
					})
				})
				vivaui.Column(c.Key("fs-adv-inbox")).Basis(0).Grow(1).Gap(4).Children(func() {
					vivaui.Text(c, "收件夹 · 访客上传的落盘处").Bold().FontSize(c.Theme().Metrics.ScaledText(12))
					vivaui.Row(c).FillWidth().Gap(6).Items(vivaui.Center).Children(func() {
						vivaui.TextField(c.Key("fileshare-inbox"), &inboxDir, "收件夹", "默认 分享根目录/inbox").Basis(0).Grow(1).Disabled(st.Running)
						if vivaui.Button(c.Key("fs-inbox-browse"), "浏览…").Outline().Small().Disabled(st.Running).Clicked() {
							browseDir(inboxDir, func(d string) { inboxDir = d })
						}
					})
				})
			})
			if st.Running {
				vivaui.Wrap(c, "运行中改目录无效：先停止再改，避免访客正读的文件突然换根。").Muted().FontSize(c.Theme().Metrics.ScaledText(12))
			} else {
				vivaui.Wrap(c, "只分享这一个目录；路径穿越与盘符注入在引擎侧三道检查一律拒绝。").Muted().FontSize(c.Theme().Metrics.ScaledText(12))
			}
			vivaui.Wrap(c, "安全提醒：同网段任何拿到访问地址的设备都能读写分享目录，地址外泄=钥匙外泄；只在对自家开放的网络上使用，用完点「停止」。").
				Color(c.Theme().WarningColor()).FontSize(c.Theme().Metrics.ScaledText(12))
		})
	}

	return func(c vivaui.C) {
		merge()
		st := srv.Status()
		wide := c.Bounds().Width >= fileshareWideWindow
		if st.Running && len(st.URLs) > 0 {
			if target := st.URLs[0]; target != qrURL {
				qrURL = target
				bm, err := fileshareQRBitmap(target, fileshareQRSize)
				qrBitmap, qrErr = bm, ""
				if err != nil {
					qrErr = "二维码渲染失败：" + err.Error()
				}
			}
		} else {
			qrURL, qrBitmap, qrErr = "", vivaui.Bitmap{}, ""
		}

		vivaui.Column(c).Fill().Gap(10).Children(func() {
			pageHead(c)
			statusLine(c)
			if wide {
				vivaui.Row(c.Key("fs-body")).FillWidth().Basis(0).Grow(1).Gap(10).Children(func() {
					accessCard(c, st, true)
					vivaui.Column(c.Key("fs-right")).Basis(0).Grow(1).Gap(10).Children(func() {
						shareCard(c)
						logCard(c, true)
					})
				})
				advancedCard(c, st)
			} else {
				vivaui.Scroll(c.Key("fs-scroll")).Fill().ScrollbarLabels("滚动快传工作台", "").Children(func() {
					vivaui.Column(c).FillWidth().Gap(10).Children(func() {
						accessCard(c, st, false)
						shareCard(c)
						logCard(c, false)
						advancedCard(c, st)
					})
				})
			}
		})
	}
}

// fileshareDropEntry 是「本次已扔」列表的一行（大小由页面 stat 一次，话术走全站口径）。
type fileshareDropEntry struct {
	Name string
	Size string
}
