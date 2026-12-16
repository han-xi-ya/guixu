package main

// 局域网快传页：本机起 HTTP 传输站，同网段设备扫码/输地址互传文件与文本便签。
// 引擎在 internal/fileshare（数值、URL、日志文案全部后端算好，本页只搬运）。
// 先连接设备，再选择发送或接收。高级设置和传输日志在操作区之后。

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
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
	// fileshareWideWindow 是高级设置的横排断点。
	fileshareWideWindow = 900
	// 保留扫码所需的留白，避免连接区挤掉收发入口。
	fileshareQRSize = 128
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
// 成功但没有私网地址与枚举失败不同：前者更新 URL 为回环地址，后者保留上次结果。
func fileshareHostHints() ([]string, error) {
	addrs, err := lanneighbor.Addresses()
	if err != nil {
		return nil, err
	}
	var hosts []string
	for _, a := range addrs {
		if a.IP.Is4() && a.IP.IsPrivate() {
			hosts = append(hosts, a.IP.String())
		}
	}
	return hosts, nil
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

// fileshareDropOutcome 记录将文件加入分享目录的结果。
type fileshareDropOutcome struct {
	Name string
	Size int64
	Text string // 成功日志，体积走全站 SizeText 口径
	Err  error
}

// fileshareDropOne 复制单个文件：base 名清洗 → 拒目录/特殊条目 → 重名递增定名。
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
		return fail(fmt.Errorf("「%s」不是普通文件，请选择文件而非目录或特殊条目", base))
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
	return fileshareView(getFileshareServer(), inv, fileshareHostHints, procexec.OpenDirectory)
}

func fileshareView(srv *fsx.Server, inv *vivaapp.Invalidator, hostHints func() ([]string, error), openDirectory func(string) error) func(vivaui.C) {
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

	cfg := srv.Config()
	portText := strconv.Itoa(cfg.Port)
	shareDir, inboxDir := cfg.ShareDir, cfg.InboxDir
	var notice, noticeKind, hint string
	var events []fsx.Event
	var selectedURL, qrURL string
	var qrBitmap vivaui.Bitmap
	var qrErr string
	var dropping, pickingDir bool
	advanced := false
	var notesOpen bool
	notesDirty := true
	var notes []fsx.Note
	var selectedNote fsx.Note
	var logList vivaui.ListState

	merge := func() {
		if fresh := queue.take(); len(fresh) > 0 {
			for _, e := range fresh {
				if e.Kind == "note" {
					notesDirty = true
					break
				}
			}
			events = append(events, fresh...)
			if len(events) > fileshareEventLimit {
				events = events[len(events)-fileshareEventLimit:]
			}
		}
	}
	setNotice := func(kind, text string) { noticeKind, notice = kind, text }
	pendingInbox := func() string {
		if strings.TrimSpace(inboxDir) != "" {
			return inboxDir
		}
		if strings.TrimSpace(shareDir) != "" {
			return filepath.Join(shareDir, "inbox")
		}
		return ""
	}
	refreshHints := func() {
		hosts, err := hostHints()
		switch {
		case err != nil:
			hint = "读取网卡失败，访问地址未更新：" + err.Error()
		case len(hosts) == 0:
			srv.SetHostHints(nil)
			hint = "未找到可用的私网 IPv4 地址；回环地址仅供本机打开。"
		default:
			srv.SetHostHints(hosts)
			hint = ""
		}
	}

	// ---- 动作（启停口径沿用现页：端口/目录先验后动，失败原样上屏） ----

	startStation := func() {
		notice = ""
		port, err := strconv.Atoi(strings.TrimSpace(portText))
		if err != nil || port < 1 || port > 65535 {
			err = fmt.Errorf("端口需为 1 至 65535 的整数")
		}
		if err == nil {
			if strings.TrimSpace(shareDir) == "" {
				err = fmt.Errorf("请先选择分享目录")
			} else if fi, e := os.Stat(shareDir); e == nil && !fi.IsDir() {
				err = fmt.Errorf("分享根目录不是目录：%s", shareDir)
			}
		}
		if err != nil {
			setNotice("err", err.Error())
			return
		}
		cfg := srv.Config()
		cfg.Port, cfg.ShareDir, cfg.InboxDir = port, shareDir, pendingInbox()
		srv.SetConfig(cfg)
		refreshHints()
		if err := srv.Start(); err != nil {
			advanced = true
			setNotice("err", err.Error())
		}
	}
	stopStation := func() {
		if err := srv.Stop(); err != nil {
			setNotice("err", "停止失败："+err.Error())
		} else {
			notice, hint = "", ""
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

	// 选择框和复制都放在协程中，逐件记录成败。
	dropFiles := func(root string) {
		if dropping {
			return
		}
		dropping = true
		go func() {
			files, err := vivaapp.OpenFiles(vivaapp.OpenFileOptions{Title: "选择要分享的文件", AllowMultiple: true})
			var rootErr error
			if err == nil && len(files) > 0 && strings.TrimSpace(root) != "" {
				rootErr = os.MkdirAll(root, 0o755)
			}
			outs := make([]fileshareDropOutcome, 0, len(files))
			if err == nil {
				for _, path := range files {
					if rootErr != nil {
						outs = append(outs, fileshareDropOutcome{Err: fmt.Errorf("添加 %q 失败：%w", filepath.Base(path), rootErr)})
					} else {
						outs = append(outs, fileshareDropOne(root, path, os.Stat, fileshareCopyFile))
					}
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
					queue.publish(fsx.Event{At: time.Now(), Kind: "local", Text: o.Text})
				}
				switch {
				case ok > 0 && bad == 0:
					setNotice("ok", "已添加 "+strconv.Itoa(ok)+" 件分享文件")
				case ok == 0 && bad > 0:
					setNotice("err", strconv.Itoa(bad)+" 件全部失败，逐件原因见传输日志")
				case bad > 0:
					setNotice("err", strconv.Itoa(ok)+" 件成功、"+strconv.Itoa(bad)+" 件失败，失败逐件原因见传输日志")
				}
				wake()
			})
		}()
	}

	openFolder := func(root, label string) {
		if strings.TrimSpace(root) == "" {
			setNotice("err", "请先在高级设置中填写目录")
			return
		}
		go func() {
			err := os.MkdirAll(root, 0o755)
			if err == nil {
				err = openDirectory(root)
			}
			uiPost(func() {
				if err != nil {
					setNotice("err", "打开"+label+"失败："+err.Error())
				}
			})
		}()
	}

	// ---- 版面 ----

	pageHead := func(c vivaui.C) {
		vivaui.Row(c.Key("fs-head")).FillWidth().Shrink(0).Gap(10).Items(vivaui.Center).Children(func() {
			gx.Logo(c, spec.FeatureFileshare, 30)
			vivaui.Text(c, "局域网快传").Bold().FontSize(c.Theme().Metrics.ScaledText(22))
		})
	}

	statusLine := func(c vivaui.C) {
		if notice == "" {
			return
		}
		vivaui.Row(c.Key("fs-status")).FillWidth().Shrink(0).Gap(6).Items(vivaui.Center).Children(func() {
			line := vivaui.Wrap(c, notice).Basis(0).Grow(1).FontSize(c.Theme().Metrics.ScaledText(12))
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

	accessCard := func(c vivaui.C, st fsx.Status, qrBeside bool) {
		card := gx.Card(c.Key("fs-access")).Shrink(0)
		card.Children(func() {
			vivaui.Row(c.Key("fs-access-head")).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
				vivaui.Text(c, "连接设备").Bold().FontSize(c.Theme().Metrics.ScaledText(17)).Grow(1)
				if st.Running {
					gx.Badge(c, "运行中 · 端口 "+strconv.Itoa(st.Port), gx.BadgeAccent).Shrink(0)
				} else {
					gx.Badge(c, "未启动", gx.BadgeNeutral).Shrink(0)
				}
			})
			if !st.Running {
				vivaui.Wrap(c, "启动后用同一网络的设备扫码。仅在可信网络使用，无需登录。").Muted().FontSize(c.Theme().Metrics.ScaledText(12))
				if gx.Button(c.Key("fileshare-start"), "启动传输站", gx.ButtonPrimary).Disabled(pickingDir).Clicked() {
					startStation()
				}
			} else {
				var body vivaui.Box
				if qrBeside {
					body = vivaui.Row(c.Key("fs-access-body")).FillWidth().Gap(12).Items(vivaui.Center)
				} else {
					body = vivaui.Column(c.Key("fs-access-body")).FillWidth().Gap(10)
				}
				// 先处理地址选择，再按同一帧的选择生成二维码。
				body.Children(func() {
					controls := vivaui.Column(c.Key("fs-address-controls")).FillWidth().Gap(6)
					if qrBeside {
						controls = controls.Basis(0).Grow(1)
					}
					controls.Children(func() {
						if len(st.URLs) > 1 {
							vivaui.Select(c.Key("fs-address-select"), &selectedURL, st.URLs, func(url string) string { return url }).
								FillWidth().Label("选择访问地址").Hint("选择与访客设备同一网络的地址")
						} else {
							vivaui.Text(c, selectedURL).Mono().Ellipsis().FillWidth()
						}
						vivaui.Flow(c.Key("fs-address-actions")).FillWidth().Gap(6).Items(vivaui.Center).Children(func() {
							if vivaui.Button(c.Key("fs-copy"), "复制地址").Outline().Small().Clicked() {
								if err := vivaui.SetClipboardText(selectedURL); err != nil {
									setNotice("err", "复制失败："+err.Error())
								} else {
									setNotice("ok", "访问地址已复制")
								}
							}
							if vivaui.Button(c.Key("fileshare-refresh"), "刷新地址").Ghost().Small().Clicked() {
								refreshHints()
							}
							if vivaui.Button(c.Key("fileshare-stop"), "停止传输站").Outline().Small().Clicked() {
								stopStation()
							}
						})
						vivaui.Wrap(c, "同一网络扫码连接。无需登录，用完请停止。").Muted().FontSize(c.Theme().Metrics.ScaledText(12))
					})
					if selectedURL != qrURL {
						qrURL = selectedURL
						bitmap, err := fileshareQRBitmap(qrURL, fileshareQRSize)
						qrBitmap, qrErr = bitmap, ""
						if err != nil {
							qrErr = "二维码生成失败：" + err.Error()
						}
					}
					if qrErr != "" {
						vivaui.Wrap(c, qrErr).FontSize(c.Theme().Metrics.ScaledText(12)).Color(c.Theme().Danger)
					} else if qrBitmap.Width > 0 {
						vivaui.Image(c.Key("fileshare-qr"), qrBitmap).Size(fileshareQRSize, fileshareQRSize).Shrink(0)
					}
				})
				if hint != "" {
					vivaui.Wrap(c, hint).Color(c.Theme().WarningColor()).FontSize(c.Theme().Metrics.ScaledText(12))
				}
			}
		})
	}

	actionCard := func(c vivaui.C, key string, paired bool) vivaui.Box {
		card := gx.Card(c.Key(key)).Shrink(0)
		if paired {
			card = card.Basis(0).Grow(1).Shrink(1)
		}
		return card
	}
	shareCard := func(c vivaui.C, root string, running, paired bool) {
		actionCard(c, "fs-share", paired).Children(func() {
			vivaui.Text(c, "从电脑发送").Bold().FontSize(c.Theme().Metrics.ScaledText(17))
			vivaui.Flow(c.Key("fs-share-actions")).FillWidth().Gap(6).Items(vivaui.Center).Children(func() {
				label := "选择文件…"
				if dropping {
					label = "正在添加…"
				}
				if gx.Button(c.Key("fs-drop"), label, gx.ButtonPrimary).Small().Disabled(dropping).Clicked() {
					dropFiles(root)
				}
				if vivaui.Button(c.Key("fs-open-dir"), "打开分享文件夹").Outline().Small().Tooltip(root).Clicked() {
					openFolder(root, "分享文件夹")
				}
			})
			vivaui.Row(c.Key("fs-share-location")).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
				name := filepath.Base(root)
				if name == string(filepath.Separator) {
					name = root
				}
				vivaui.Text(c, "分享目录："+name).Muted().FontSize(c.Theme().Metrics.ScaledText(12)).Basis(0).Grow(1).Ellipsis()
				hint := root + "\n启动后，访客可浏览和下载此目录的文件。"
				if running {
					hint = root + "\n停止传输站后可更换目录。"
				}
				if vivaui.Button(c.Key("fs-share-browse"), "选择分享目录…").Outline().Small().
					Disabled(running || pickingDir || dropping).Tooltip(hint).Clicked() {
					browseDir(root, func(d string) { shareDir = d })
				}
			})
		})
	}
	receiveCard := func(c vivaui.C, dir string, st fsx.Status, paired bool) {
		actionCard(c, "fs-receive", paired).Children(func() {
			vivaui.Row(c.Key("fs-receive-head")).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
				vivaui.Text(c, "接收到电脑").Bold().FontSize(c.Theme().Metrics.ScaledText(17)).Grow(1)
				gx.Badge(c, fmt.Sprintf("已收到 %d 件", st.Uploads), gx.BadgeNeutral).Shrink(0)
			})
			vivaui.Flow(c.Key("fs-receive-actions")).FillWidth().Gap(6).Items(vivaui.Center).Children(func() {
				if vivaui.Button(c.Key("fs-open-inbox"), "打开收件夹").Outline().Small().Disabled(dir == "").Clicked() {
					openFolder(dir, "收件夹")
				}
				label := fmt.Sprintf("文本便签 · %d", st.Notes)
				if notesOpen {
					label = "收起便签"
				}
				if vivaui.Button(c.Key("fs-notes-toggle"), label).Outline().Small().Clicked() {
					notesOpen = !notesOpen
				}
			})
		})
	}
	textNotes := func(c vivaui.C) {
		if notesDirty {
			notesDirty = false
			notes = srv.RecentNotes()
		}
		gx.Card(c.Key("fs-notes")).Shrink(0).Children(func() {
			vivaui.Text(c, "收到的文本便签").Bold().FontSize(c.Theme().Metrics.ScaledText(17))
			if len(notes) == 0 {
				vivaui.Wrap(c, "还没有收到文本。让对方打开快传网页的「文本便签」发送。").Muted()
				return
			}
			note := selectedNote
			if !slices.Contains(notes, note) {
				note = notes[0]
			}
			if len(notes) > 1 {
				before := note
				vivaui.Select(c.Key("fs-note-select"), &note, notes, func(n fsx.Note) string {
					line, _, _ := strings.Cut(n.Text, "\n")
					line = strings.TrimSuffix(line, "\r")
					for i := range line {
						if i >= 60 {
							line = line[:i] + "…"
							break
						}
					}
					return n.TimeText + " · " + line
				}).FillWidth().Label("选择收到的文本便签")
				if note != before {
					selectedNote = note
				}
			}
			vivaui.Row(c.Key("fs-note-actions")).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
				if len(notes) == 1 {
					vivaui.Text(c, note.TimeText+" · "+note.From).Muted().Basis(0).Grow(1).Ellipsis()
				}
				if vivaui.Button(c.Key("fs-copy-note"), "复制文本").Outline().Small().Clicked() {
					if err := vivaui.SetClipboardText(note.Text); err != nil {
						setNotice("err", "复制文本失败："+err.Error())
					} else {
						setNotice("ok", "便签文本已复制")
					}
				}
			})
			vivaui.Scroll(c.Key("fs-note-text-"+note.ID)).FillWidth().Height(96).ScrollbarLabels("滚动便签正文", "").Children(func() {
				vivaui.Wrap(c, note.Text).FillWidth()
			})
		})
	}

	// 日志在操作区之后，独立列表保留跟随最新记录和回看能力。
	logCard := func(c vivaui.C) {
		card := gx.Card(c.Key("fs-log")).Shrink(0)
		if len(events) > 0 {
			card = card.Height(248)
		}
		card.Children(func() {
			vivaui.Row(c.Key("fs-log-head")).FillWidth().Shrink(0).Gap(8).Items(vivaui.Center).Children(func() {
				vivaui.Text(c, "传输日志").Bold().FontSize(c.Theme().Metrics.ScaledText(17)).Basis(0).Grow(1)
				if len(events) > 0 && vivaui.Button(c.Key("fileshare-clear-log"), "清空日志").Outline().Small().Clicked() {
					events = nil
				}
			})
			if len(events) == 0 {
				vivaui.Text(c, "暂无传输记录").Muted()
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
	advancedCard := func(c vivaui.C, st fsx.Status, wide bool) {
		gx.Card(c.Key("fs-adv")).FillWidth().Shrink(0).Children(func() {
			vivaui.Row(c.Key("fs-adv-head")).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
				arrow := "▸"
				if advanced {
					arrow = "▾"
				}
				if gx.Button(c.Key("fs-adv-toggle"), arrow+" 高级设置", gx.ButtonInline).Ghost().Clicked() {
					advanced = !advanced
				}
				if st.Running {
					vivaui.Text(c, "停止后可修改端口和目录").Muted().FontSize(c.Theme().Metrics.ScaledText(11)).Basis(0).Grow(1).Ellipsis()
				}
			})
			if !advanced {
				return
			}
			var fields vivaui.Box
			if wide {
				fields = vivaui.Row(c.Key("fs-adv-fields")).FillWidth().Gap(10).Items(vivaui.End)
			} else {
				fields = vivaui.Column(c.Key("fs-adv-fields")).FillWidth().Gap(10)
			}
			fields.Children(func() {
				dirField := func(key string) vivaui.Box {
					field := vivaui.Column(c.Key(key)).Gap(4)
					if wide {
						return field.Basis(0).Grow(1)
					}
					return field.FillWidth()
				}
				vivaui.Column(c.Key("fs-adv-port")).Shrink(0).Gap(4).Children(func() {
					vivaui.Text(c, "监听端口").Bold().FontSize(c.Theme().Metrics.ScaledText(12))
					vivaui.TextField(c.Key("fileshare-port"), &portText, "端口", "1-65535").Width(110).Disabled(st.Running)
				})
				dirField("fs-adv-inbox").Children(func() {
					vivaui.Text(c, "收件夹 · 保存访客上传的文件").Bold().FontSize(c.Theme().Metrics.ScaledText(12))
					vivaui.Row(c).FillWidth().Gap(6).Items(vivaui.Center).Children(func() {
						vivaui.TextField(c.Key("fileshare-inbox"), &inboxDir, "收件夹", "留空使用分享根目录下的 inbox").Basis(0).Grow(1).Disabled(st.Running)
						if vivaui.Button(c.Key("fs-inbox-browse"), "浏览…").Outline().Small().Disabled(st.Running).Clicked() {
							browseDir(pendingInbox(), func(d string) { inboxDir = d })
						}
					})
				})
			})
			vivaui.Wrap(c, "访客可浏览分享根目录内的文件。若收件夹也在其中，收到的文件同样可被访客下载。").
				Muted().FontSize(c.Theme().Metrics.ScaledText(12))
		})
	}

	return func(c vivaui.C) {
		merge()
		st := srv.Status()
		width := c.Bounds().Width
		wide := width >= fileshareWideWindow
		paired := width >= 490
		if len(st.URLs) == 0 {
			selectedURL, qrURL, qrBitmap, qrErr = "", "", vivaui.Bitmap{}, ""
		} else if !slices.Contains(st.URLs, selectedURL) {
			selectedURL = st.URLs[0]
		}
		share, inbox := shareDir, pendingInbox()
		if st.Running {
			share, inbox = st.ShareDir, st.InboxDir
		}
		actions := func() {
			shareCard(c, share, st.Running, paired)
			receiveCard(c, inbox, st, paired)
		}
		vivaui.Column(c).Fill().Gap(10).Children(func() {
			pageHead(c)
			statusLine(c)
			vivaui.Scroll(c.Key("fs-scroll")).Fill().ScrollbarLabels("滚动快传工作台", "").Children(func() {
				vivaui.Column(c).FillWidth().Gap(10).Children(func() {
					accessCard(c, st, width >= 430)
					if paired {
						vivaui.Row(c.Key("fs-actions")).FillWidth().Gap(10).Items(vivaui.Stretch).Children(actions)
					} else {
						actions()
					}
					if notesOpen {
						textNotes(c)
					}
					advancedCard(c, st, wide)
					logCard(c)
				})
			})
		})
	}
}
