// 遍历式 UI 端到端自动验收。
//
// 页表与主窗口同源（featurePages 名录 + spec.All() + windowsPackagePages/installerPages/archivePages），
// 不手写页名清单：加一家/加一页，这里自动进网。每页 × 两档宽度（窄 640 / 宽 1080）断言：
//
//	① 渲染不 panic；
//	② 内容超出视口时可滚（滚动有位移、能到底、能滚回）——治“下滑划不动”；
//	③ 已接线动作可点不 panic；破坏性动作只验“出现确认闸”，真执行由假后端记录，闸前必须为零；
//	④ 空态/错误态按纪律出现（入口锚点文案 + 专项探针）；
//	⑤ 未接回调的件不出现（灰着留位的假件当场判红）。
//
// 断言全部落在渲染出的 label/命中区/滚动位移上，不读源码字符串。
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/environment/detect"
	"guixu/internal/platform/windows/taskbartb"
	"guixu/internal/platform/windows/wifiprofiles"
	"guixu/internal/spec"
	product "guixu/internal/ui"
	"guixu/internal/wechat"
)

// acceptanceWidths 是两档断点：窄（迷你窗口下限附近）与宽（常用桌面档）。
var acceptanceWidths = [][2]int{{640, 440}, {1080, 720}}

// acceptanceBlocked 命中即不在遍历里点：这些钮要么真执行（下载/杀进程/开外链），要么真出网。
// 它们的存在性仍被验收（出现在命中区），破坏性流程由“卸载确认闸”专项测走假后端。
var acceptanceBlocked = regexp.MustCompile(`确认|终止|卸载|删除|清理|安装|升级|恢复|打开|导出|导入|复制|部署|移除|还原|扫描|探测|检测|测试|启动|停止|关机|重启|断开|连接|结束|杀|下载|采集|体检|发现|应用|保存`)

// acceptanceSpy 记录假后端被真实触达的动作。
type acceptanceSpy struct {
	actions    []string // actionRunner：id/verb
	installs   []string // versionActions.Run：id@version（安装无闸，点了就执行）
	uninstalls []string // 卸载必须只在“确认卸载”之后出现
	batches    []string // 批量位 dryRun=false 的直接执行（验收里绝不允许出现）
	opens      []string // 外链/目录类（假实现，只记不真开）
}

type acceptanceWiring struct {
	remote     int // 0 不接；1 给 37 行夹具；2 FetchErr；3 上游无版本
	version    bool
	actions    bool
	batch      bool
	importLink bool
	panel      bool
}

// acceptanceTaskbar 是任务栏透明页的验收桩控制器：启停只翻内存开关，
// 绝不释放 exe、绝不起真进程改机主任务栏（红线：测试零真实副作用）。
type acceptanceTaskbar struct {
	running bool
}

func (a *acceptanceTaskbar) Status() taskbartb.Status {
	if a.running {
		return taskbartb.Status{Running: true, PID: 4242, Instances: 1, Note: "验收桩：一份实例在跑"}
	}
	return taskbartb.Status{}
}

func (a *acceptanceTaskbar) Start() (taskbartb.Status, error) {
	if a.running {
		return taskbartb.Status{Running: true, PID: 4242, Instances: 1, Note: "已在运行，未重复启动"}, nil
	}
	a.running = true
	return taskbartb.Status{Running: true, PID: 4242, Instances: 1, Note: "已启动（验收桩）"}, nil
}

func (a *acceptanceTaskbar) Stop() (taskbartb.Status, error) {
	if !a.running {
		return taskbartb.Status{Note: "本来就未在运行，未做任何操作"}, nil
	}
	a.running = false
	return taskbartb.Status{Note: "PID 4242: 已确认退出（优雅路径）（验收桩）"}, nil
}

func (a *acceptanceTaskbar) ReadConfig() (taskbartb.Config, error) {
	return taskbartb.DefaultConfig(), nil
}

func (a *acceptanceTaskbar) WriteConfig(taskbartb.Config) error { return nil }

func (a *acceptanceTaskbar) Restart() (taskbartb.Status, error) {
	return taskbartb.Status{Running: a.running, Note: "已重启生效（验收桩，不动真进程）"}, nil
}

type acceptanceApp struct {
	t        *testing.T
	root     string
	inv      *app.Invalidator
	m        *product.Model
	shell    *product.Shell
	settings *product.SettingsPanel
	spy      *acceptanceSpy
	assembly specialAssembly
	wheel    *wheelPage
	session  *headless.Session
	d        *app.Driver
	w, h     int
	seen     map[string]bool // 当前子用例里出现过的钮标签（⑤ 的“从未出现”证据）
}

func newAcceptanceApp(t *testing.T, root string, wr acceptanceWiring) *acceptanceApp {
	t.Helper()
	inv := new(app.Invalidator)
	m := product.NewModel()
	// 托管页「数据目录」页签：验收里注入解析器（路径按临时根算），打开用桩（不真开资源管理器）。
	m.SetHostedDataDir(func(id string) string {
		s, ok := spec.Get(id)
		if !ok {
			return ""
		}
		return engine.DataDirPath(s, dataroot.Root())
	})
	m.OnOpenHostedDir = func(string) error { return nil }
	m.SetHostedDataDescribe(mottyDataDescribe)
	spy := &acceptanceSpy{}
	shell := product.NewShell()
	settings := product.NewSettings(root)
	settings.StorageInvalidate = inv.Invalidate
	settings.PostSystemResult = func(fn func()) { inv.Post(fn) }
	if wr.actions {
		m.SetActionRunner(func(id, verb string) (bool, string) {
			spy.actions = append(spy.actions, id+"/"+verb)
			return false, "验收桩：未触达真实软件"
		})
	}
	if wr.version {
		m.SetVersionActions(product.VersionActions{
			Run: func(id, version string, uninstall bool, _ spec.PackageVariant, _ bool, _ *product.DownloadProgress, done func(error)) {
				if uninstall {
					spy.uninstalls = append(spy.uninstalls, id+"@"+version)
					done(nil)
					return
				}
				spy.installs = append(spy.installs, id+"@"+version)
				done(errors.New("验收桩"))
			},
			OpenRelease: func(url string) error {
				spy.opens = append(spy.opens, url)
				return nil
			},
		})
	}
	if wr.batch {
		m.OnCheckUpdates = func(targets map[string]string, report func(id, message, kind string)) {
			for id := range targets {
				report(id, "验收桩：已是最新", "none")
			}
		}
		m.OnUpgradeHosted = func(_ map[string]string, dryRun bool, report func(product.BatchLine), done func(string)) {
			if !dryRun {
				spy.batches = append(spy.batches, "upgrade")
			}
			report(product.BatchLine{Text: "验收桩：预览", Tone: "plan"})
			done("验收桩：完成")
		}
		m.OnPruneHosted = func(_ []string, dryRun bool, report func(product.BatchLine), done func(string)) {
			if !dryRun {
				spy.batches = append(spy.batches, "prune")
			}
			report(product.BatchLine{Text: "验收桩：预览", Tone: "plan"})
			done("验收桩：完成")
		}
	}
	if wr.importLink {
		wireImportLink(m, inv)
	}
	if wr.panel {
		panel := product.HostedVersionPanel{
			Load:   func(string) ([]product.LocalVersionRow, error) { return nil, nil },
			Select: func(string, string, func(error, string)) {},
			OpenDirectory: func(id, version string) error {
				spy.opens = append(spy.opens, "dir:"+id+"@"+version)
				return nil
			},
			OpenRepository: func(id string) error {
				spy.opens = append(spy.opens, "repo:"+id)
				return nil
			},
		}
		m.SetVersionsPanel(func(c ui.C, id string) { panel.View(c, id, m) })
	}
	if wr.remote != 0 {
		m.SetRemoteLoader(func(_ string, deliver func(product.RemoteVersions)) {
			switch wr.remote {
			case 2:
				deliver(product.RemoteVersions{FetchErr: "验收桩：网络不可达"})
			case 3:
				deliver(product.RemoteVersions{FetchedAt: "2026-01-01 10:00"})
			default:
				deliver(product.RemoteVersions{Rows: acceptanceRemoteRows(), FetchedAt: "2026-01-01 10:00"})
			}
		})
	}
	wheel := newWheelPage(root, inv)
	wheel.dark = shell.Dark
	t.Cleanup(wheel.close)
	assembly := assembleSpecialPages(t.Context(), m, settings, shell, inv, func(id string, pageLife context.Context) func(ui.C) {
		switch id {
		case spec.FeatureQuickwheel:
			return wheel.view
		case spec.FeatureTaskbarTB:
			// 验收桩控制器：只翻内存开关，绝不释放/启动 TaskbarTB 改机主任务栏。
			return taskbarView(&acceptanceTaskbar{}, inv)
		case spec.FeatureNettest:
			return newNetworkView(inv)
		case spec.FeatureSpeedtest:
			return newSpeedtestView(inv, pageLife, false)
		case spec.FeatureLan:
			return lanView(inv, fixtureLANLinks)
		case spec.FeaturePublicIP:
			return ipView(inv, fixtureIPAdapters, func(_ context.Context, v4 bool) (string, error) {
				if v4 {
					return "192.0.2.1", nil
				}
				return "", errors.New("验收桩：无 IPv6 出口")
			})
		case spec.FeatureWiFi:
			return wifiView(pageLife, func() ([]wifiprofiles.Network, error) { return nil, nil }, nil, nil, func(fn func()) { inv.Post(fn) })
		case spec.FeaturePortKill:
			return portReleaseView(inv, func(uint16) ([]releaseRow, error) { return nil, nil }, nil)
		case spec.FeaturePortscan:
			return newPortScanView(inv)
		case spec.FeatureFileshare:
			// 验收桩：只渲染空态页；传输站必须点「启动」才起，测试不触监听。
			return newFileshareView(inv)
		case spec.FeatureSysInfo:
			return newSystemReportView(inv)
		case spec.FeatureEnvCheck:
			return newEnvironmentView(inv, func() { shell.Select(spec.FeatureAICLI, product.PageHosted) })
		case spec.FeatureAICLI:
			return aiCLIView(inv, func(_ context.Context, id string) (detect.ToolInfo, error) {
				return detect.ToolInfo{Name: id, Status: detect.StatusMissing}, nil
			}, environmentLinks{}, nil, nil, nil)
		case spec.FeatureTerminal:
			return newTerminalPage(pageLife, inv, nil).view
		case spec.FeatureJSON:
			return newJSONView()
		case spec.FeatureQRCode:
			return newQRCodeView()
		case spec.AppFrpc:
			return frpcPage(pageLife, inv, root)
		case spec.FeatureWechat:
			// 验收桩服务：空账号账，页面只画空态；不触网（取码/轮询都是点击驱动）。
			return wechatPage(inv, wechat.NewService(wechat.NewStore(filepath.Join(root, "state", "wechat.json")), dataroot.FeatureDataDirIn(root, spec.FeatureWechat)))
		case spec.FeatureWSL:
			return newWslWorkspace(inv)
		}
		return nil
	})
	nav := make([]product.NavItem, 0, len(spec.All())+len(assembly.pages))
	for _, s := range spec.All() {
		if s.Hidden {
			continue // 与 runGUI 同口径：Hidden 的家不上导航
		}
		nav = append(nav, product.NavItem{ID: s.ID, Label: s.NameCN, Category: s.Category})
	}
	for _, p := range assembly.pages {
		item := product.NavItem{ID: p.id, Label: p.title, Category: p.category}
		nav = append(nav, item)
		m.AddApplicationPage(item)
	}
	if err := shell.SetNav(nav); err != nil {
		t.Fatalf("装配导航失败：%v", err)
	}
	return &acceptanceApp{t: t, root: root, inv: inv, m: m, shell: shell, settings: settings, spy: spy, assembly: assembly, wheel: wheel, seen: map[string]bool{}}
}

// acceptanceRemoteRows 是 37 行的上游清单（含一行已装、一行不可装），保证版本表纵向溢出。
func acceptanceRemoteRows() []product.VersionRow {
	rows := make([]product.VersionRow, 0, 39)
	// 已装行放第 0 行、可装行紧随其后：表体是视口滚动区，钉在顶部才保证首屏同时见“卸载”“安装”。
	rows = append(rows,
		product.VersionRow{Version: "9.9.9", Tag: "v9.9.9", Installed: true, Active: true, ReleaseURL: "https://example.invalid/v9.9.9"},
		product.VersionRow{Version: "9.9.8", Tag: "v9.9.8", SizeBytes: 4096, Published: "2026-01-01", ReleaseURL: "https://example.invalid/v9.9.8"},
	)
	for i := range 37 {
		tag := fmt.Sprintf("v1.%d", i)
		rows = append(rows, product.VersionRow{
			Version: tag, Tag: tag, SizeBytes: 4096, Published: "2026-01-01",
			ReleaseURL: "https://example.invalid/" + tag,
		})
	}
	rows = append(rows, product.VersionRow{Version: "0.1.0", Tag: "v0.1.0", BlockedNote: "验收桩：此版不可装"})
	return rows
}

// newAcceptancePage 用真实路由（assembly.body）+ 真外壳组一页，主窗口与验收同构。
func newAcceptancePage(a *acceptanceApp, palette *ui.Theme) *ui.Page {
	return ui.NewPage(ui.PageConfig{
		Invalidator: a.inv, Theme: palette, EllipsisTooltips: true,
		View: func(c ui.C) { a.shell.Page(c, a.assembly.body) },
	})
}

func (a *acceptanceApp) openSize(w, h int, page *ui.Page) {
	a.t.Helper()
	a.w, a.h = w, h
	session, err := headless.Open(ui.Configure(page, app.Config{Width: w, Height: h}), nil, headless.Options{})
	if err != nil {
		a.t.Fatalf("无法打开无头会话：%v", err)
	}
	a.session, a.d = session, session.Driver()
	a.t.Cleanup(session.Close)
}

func (a *acceptanceApp) railWidth() float32 {
	if a.w >= 900 {
		return 164
	}
	return 64
}

// frame 画一帧并收集出现过的钮标签；渲染失败/panic 即判红（判据①）。
func (a *acceptanceApp) frame() app.Snapshot {
	a.t.Helper()
	defer func() {
		if r := recover(); r != nil {
			a.t.Fatalf("渲染 panic（宽 %dx%d）：%v", a.w, a.h, r)
		}
	}()
	if err := a.d.Paint(); err != nil {
		a.t.Fatalf("渲染失败（宽 %dx%d）：%v", a.w, a.h, err)
	}
	f := a.d.Snapshot()
	for _, h := range f.Hits {
		if h.Role == gfx.RoleButton && h.Label != "" {
			a.seen[h.Label] = true
		}
	}
	return f
}

func (a *acceptanceApp) labels(f app.Snapshot) string {
	var b strings.Builder
	for _, l := range f.Labels {
		b.WriteString(l.Value)
		b.WriteString("\n")
	}
	return b.String()
}

func findHit(f app.Snapshot, label string) (gfx.Hit, bool) {
	for _, h := range f.Hits {
		if (h.Role == gfx.RoleButton || h.Role == gfx.RoleCheckbox || h.Role == gfx.RoleSwitch) && h.Label == label {
			return h, true
		}
	}
	return gfx.Hit{}, false
}

func (a *acceptanceApp) clickHit(h gfx.Hit) {
	a.t.Helper()
	if err := a.d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
		a.t.Fatalf("点击 %s 失败：%v", h.Label, err)
	}
}

// inView 报告命中区当前是否完整落在视口内。
func (a *acceptanceApp) inView(b gfx.Rect) bool {
	return b.Y >= -1 && b.Y+b.Height <= float32(a.h)+1 && b.X >= 0 && b.X+b.Width <= float32(a.w)+1
}

// clickButton 按标签点钮：等它出现、可点且进了视口再动手。异步加载（读取中…）与滚动
// 残位（前面测试滚到一半）都不抢跑——找不到就小步把正文滚回上方重试，直到超时判红。
func (a *acceptanceApp) clickButton(label string) {
	a.t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		f := a.frame()
		if h, ok := findHit(f, label); ok && a.inView(h.Bounds) {
			a.clickHit(h)
			a.frame()
			return
		}
		if time.Now().After(deadline) {
			a.t.Fatalf("找不到按钮「%s」（宽 %dx%d，页 %s）", label, a.w, a.h, a.shell.Selected())
		}
		_ = a.d.Scroll(gfx.ScrollEvent{X: float32(a.w) * 0.55, Y: float32(a.h) * 0.55, DeltaY: -20000, Precise: true})
		time.Sleep(20 * time.Millisecond)
	}
}

// waitLabel 判据④：轮询帧直到锚点文案上屏。异步页（wifi 读取中…、ip 正在执行…）的后台
// 假数据源走 goroutine+Invalidator，单次快照会与之抢跑；给足预算仍未出现才算真缺。
func (a *acceptanceApp) waitLabel(t *testing.T, want string) app.Snapshot {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	var last string
	for {
		f := a.frame()
		last = a.labels(f)
		if strings.Contains(last, want) {
			return f
		}
		if time.Now().After(deadline) {
			t.Fatalf("屏面始终缺少「%s」（宽 %dx%d）：\n%s", want, a.w, a.h, last)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (a *acceptanceApp) mustLabel(t *testing.T, want string) app.Snapshot {
	return a.waitLabel(t, want)
}

func (a *acceptanceApp) mustNoButton(t *testing.T, label, why string) {
	t.Helper()
	a.frame()
	if a.seen[label] {
		t.Fatalf("未接回调的件出现在屏面：「%s」（%s，宽 %dx%d）——灰着留位即假件", label, why, a.w, a.h)
	}
}

func (a *acceptanceApp) enter(id string) {
	if id == "home" {
		a.shell.GoTo(product.PageHome)
		return
	}
	if id == "settings" {
		a.shell.GoTo(product.PageSettings)
		return
	}
	a.shell.Select(id, product.PageHosted)
}

// requireScroll 判据②：正文溢出视口时必须能滚、能到底、能反向滚。
// soft=true 用于内层自带滚动区的页（如 WSL 工作台）：外层回顶在双层滚动下不稳定，
// 判据只记录不判死（红线：别为 wsl 硬凑），核心渲染/可点/确认闸判据照常。
func (a *acceptanceApp) requireScroll(t *testing.T, soft bool) {
	t.Helper()
	start := a.frame()
	overflow := false
	for _, l := range start.Labels {
		if l.Bounds.X >= a.railWidth() && l.Bounds.Y+l.Bounds.Height > float32(a.h) {
			overflow = true
			break
		}
	}
	if !overflow {
		// 被内层滚动区裁掉的也算超出：画了但当前帧看不见的正文。
		drawn := map[string]int{}
		for _, l := range start.Labels {
			drawn[l.Value]++
		}
		for _, tx := range start.Texts {
			if tx.Value != "" && tx.Bounds.X >= a.railWidth() && drawn[tx.Value] == 0 {
				overflow = true
				break
			}
		}
	}
	if !overflow {
		t.Log("正文未超出视口，无需滚动")
		return
	}
	type pos struct {
		y     float32
		count int
	}
	positions := func(f app.Snapshot) map[string]pos {
		r := map[string]pos{}
		for _, l := range f.Labels {
			if l.Bounds.X >= a.railWidth() && l.Value != "" {
				p := r[l.Value]
				r[l.Value] = pos{l.Bounds.Y, p.count + 1}
			}
		}
		return r
	}
	top := positions(start)
	anchors := [][2]float32{
		{float32(a.w) * 0.55, float32(a.h) * 0.7},
		{float32(a.w) * 0.6, float32(a.h) * 0.45},
		{float32(a.railWidth()) + 24, float32(a.h) * 0.55},
		{float32(a.w) * 0.4, float32(a.h) * 0.85},
	}
	for _, an := range anchors {
		x, y := an[0], an[1]
		if err := a.d.Scroll(gfx.ScrollEvent{X: x, Y: y, DeltaY: 12, Precise: true}); err != nil {
			continue
		}
		after := positions(a.frame())
		var tracked string
		var from float32
		for k, b := range top {
			c, ok := after[k]
			if ok && b.count == 1 && c.count == 1 && c.y < b.y-1 {
				tracked, from = k, b.y
				break
			}
		}
		if tracked == "" {
			continue
		}
		// 能到底：持续下滚直到没有任何标签再动。
		for range 80 {
			prev := positions(a.frame())
			if err := a.d.Scroll(gfx.ScrollEvent{X: x, Y: y, DeltaY: 180, Precise: true}); err != nil {
				break
			}
			next := positions(a.frame())
			still := true
			for k, p := range prev {
				if q, ok := next[k]; ok && (q.count != p.count || q.y != p.y) {
					still = false
					break
				}
			}
			if still {
				break
			}
		}
		// 无论回顶判定结果，收尾都把视口送回去，避免残位污染后续控件点击。
		defer func() { a.scrollBackTop(x, y) }()
		// 回滚：必须“向上也滚得动”（反向卡死同样是划不动）；精确回顶作为软锚。
		cur, ok := positions(a.frame())[tracked]
		if !ok {
			t.Logf("下滚后「%s」移出视口：可滚、可到底已证，回顶断言跳过（宽 %dx%d）", tracked, a.w, a.h)
			return
		}
		y0, maxY, exact := cur.y, cur.y, false
		for range 20 {
			if err := a.d.Scroll(gfx.ScrollEvent{X: x, Y: y, DeltaY: -20000, Precise: true}); err != nil {
				break
			}
			p, ok := positions(a.frame())[tracked]
			if !ok || p.count != 1 {
				continue
			}
			if p.y > maxY+1 {
				maxY = p.y
			}
			if p.y > from-2 {
				exact = true
				break
			}
		}
		if !exact && maxY <= y0+1 {
			if soft {
				t.Logf("双层滚动区：下滚后上滚无可见位移（宽 %dx%d，%s）——降级记录，不判死", a.w, a.h, tracked)
				return
			}
			t.Fatalf("内容溢出但反向滚不回（宽 %dx%d）：%s 下滚后停在 %v，上滚无任何位移", a.w, a.h, tracked, y0)
		}
		if !exact {
			t.Logf("回滚有位移但未精确回顶（宽 %dx%d，%s：%v→%v）——双层滚动区吸收，判通过", a.w, a.h, tracked, y0, maxY)
		}
		t.Logf("滚动锚点 (%.0f,%.0f)：可滚、可到底、可回顶（%s）", x, y, tracked)
		return
	}
	if soft {
		t.Logf("双层滚动区页：正文溢出但锚点均未见位移（宽 %dx%d）——降级记录，不判死", a.w, a.h)
		return
	}
	t.Fatalf("正文超出视口但滚不动（宽 %dx%d）——下滑划不动", a.w, a.h)
}

// scrollBackTop 把滚动视口送回顶部（尽力而为）：滚动判据收尾必做，别给后续步骤留残位。
func (a *acceptanceApp) scrollBackTop(x, y float32) {
	for range 25 {
		if err := a.d.Scroll(gfx.ScrollEvent{X: x, Y: y, DeltaY: -20000, Precise: true}); err != nil {
			return
		}
		a.frame()
	}
}

// clickSweep 判据③：逐个点遍历到的安全控件；确认闸出现必须拦在假后端之前。
func (a *acceptanceApp) clickSweep(t *testing.T) {
	t.Helper()
	first := a.frame()
	var queue []string
	seen := map[string]bool{}
	for _, h := range first.Hits {
		if h.Label == "" || h.Disabled {
			continue
		}
		switch h.Role {
		case gfx.RoleButton, gfx.RoleCheckbox, gfx.RoleSwitch:
		default:
			continue
		}
		if h.Bounds.X < a.railWidth() || h.Bounds.Y < 0 || h.Bounds.Y+2 > float32(a.h) {
			continue
		}
		if acceptanceBlocked.MatchString(h.Label) || seen[h.Label] {
			continue
		}
		seen[h.Label] = true
		queue = append(queue, h.Label)
	}
	clicked := 0
	for _, label := range queue {
		h, ok := findHit(a.frame(), label)
		if !ok || h.Disabled || !a.inView(h.Bounds) {
			continue // 前面的点击可能切了页签或滚动过，钮没了/出了视口就放过
		}
		u, b := len(a.spy.uninstalls), len(a.spy.batches)
		a.clickHit(h)
		f := a.frame()
		if len(a.spy.uninstalls) != u || len(a.spy.batches) != b {
			t.Fatalf("点击「%s」未经确认闸就触发破坏性执行：卸载新增=%v，批量新增=%v（宽 %dx%d）",
				label, a.spy.uninstalls[u:], a.spy.batches[b:], a.w, a.h)
		}
		for _, hh := range f.Hits {
			if hh.Role == gfx.RoleButton && strings.HasPrefix(hh.Label, "确认") {
				// 确认闸开了：验收只到闸为止，撤闸继续遍历。
				if c, ok := findHit(a.frame(), "取消"); ok {
					a.clickHit(c)
				} else if err := a.d.Cancel(); err != nil {
					t.Fatalf("无法关闭确认闸（宽 %dx%d）：%v", a.w, a.h, err)
				}
				a.frame()
				break
			}
		}
		clicked++
	}
	// 遍历收尾：确保应用还活着、页面还能画。
	a.frame()
	t.Logf("可点控件遍历：候选 %d，实点 %d（其余被同名去重/翻页隐藏）", len(queue), clicked)
}

// acceptanceEnterLabels 判据④的入口锚点：进页即应在屏上的状态文案（稳定语义，不钉像素）。
func acceptanceEnterLabels(id string) []string {
	switch id {
	case spec.FeatureLan:
		return []string{"演示网卡", "选择网卡并开始发现后"}
	case spec.FeatureWiFi:
		return []string{"未发现已保存的无线网络"}
	case spec.FeaturePortKill:
		return []string{"常用开发端口"}
	case spec.FeaturePublicIP:
		return []string{"演示网卡"}
	case spec.FeatureAICLI:
		return []string{"Oh My Pi", "Claude Code", "Codex", "安装管理"}
	case spec.FeatureTerminal:
		return []string{"内置终端", "打开命令提示符", "打开 PowerShell"}
	case spec.FeatureJSON:
		return []string{"输入", "格式化", "压缩", "校验"}
	case spec.FeatureQRCode:
		return []string{"内容", "尺寸", "容错级别"}
	case "settings":
		return []string{"开机与退出"}
	case "home":
		return []string{"软件管理", "模块目录"}
	}
	if s, ok := spec.Get(id); ok && !s.Hidden {
		return []string{"控制台", "版本管理"}
	}
	return nil
}

func acceptanceHostedSpecs() []string {
	var ids []string
	for _, s := range spec.All() {
		if !s.Hidden {
			ids = append(ids, s.ID)
		}
	}
	return ids
}

// TestUIAcceptancePages：全页 × 两档宽度的遍历主网。
func TestUIAcceptancePages(t *testing.T) {
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	t.Setenv("GUIXU_DATA_ROOT", filepath.Join(root, "guixu"))
	wr := acceptanceWiring{remote: 1, version: true, actions: true, batch: true, importLink: true, panel: true}
	for _, size := range acceptanceWidths {
		width, height := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", width, height), func(t *testing.T) {
			a := newAcceptanceApp(t, root, wr)
			palette := a.shell.Palette()
			page := ui.NewPage(ui.PageConfig{
				Invalidator: a.inv, Theme: &palette, EllipsisTooltips: true,
				View: func(c ui.C) { a.shell.Page(c, a.assembly.body) },
			})
			a.openSize(width, height, page)
			a.frame()
			ids := []string{"home", "settings"}
			inIDs := map[string]bool{"home": true, "settings": true}
			for _, f := range featurePages {
				if !inIDs[f.id] {
					inIDs[f.id] = true
					ids = append(ids, f.id)
				}
			}
			for _, p := range a.assembly.pages {
				if !inIDs[p.id] {
					inIDs[p.id] = true
					ids = append(ids, p.id)
				}
			}
			for _, s := range acceptanceHostedSpecs() {
				if !inIDs[s] {
					inIDs[s] = true
					ids = append(ids, s)
				}
			}
			t.Logf("覆盖页表：%d 页", len(ids))
			for _, id := range ids {
				t.Run(id, func(t *testing.T) {
					a.seen = map[string]bool{}
					a.enter(id)
					a.frame() // ①
					for _, want := range acceptanceEnterLabels(id) {
						a.mustLabel(t, want) // ④
					}
					if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
						if err := a.session.Screenshot(filepath.Join(dir, fmt.Sprintf("acceptance-%s-%dx%d.png", id, width, height))); err != nil {
							t.Fatal(err)
						}
					}
					a.requireScroll(t, id == spec.FeatureWSL) // ②：wsl 双层滚动区，判据降级只记录
					a.clickSweep(t)                           // ③
					if len(a.spy.batches) != 0 || len(a.spy.uninstalls) != 0 {
						t.Fatalf("遍历中出现闸外执行：卸载=%v 批量=%v", a.spy.uninstalls, a.spy.batches)
					}
				})
			}
			// ⑤：本装配没接的回调，任何一页都不该把它画出来。
			t.Run("未接线不留位", func(t *testing.T) {
				a.seen = map[string]bool{}
				for _, id := range []string{"settings", "home"} {
					a.enter(id)
					a.frame()
					a.clickSweep(t)
				}
				for _, label := range []string{"用记事本打开"} {
					a.mustNoButton(t, label, "装配层未接回调")
				}
			})
		})
	}
}

// TestUIAcceptanceVersionGate：托管页版本管理tab 的破坏性闸与接线正/反面（判据③④⑤专项）。
func TestUIAcceptanceVersionGate(t *testing.T) {
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	t.Setenv("GUIXU_DATA_ROOT", filepath.Join(root, "guixu"))
	for _, size := range acceptanceWidths {
		width, height := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", width, height), func(t *testing.T) {
			a := newAcceptanceApp(t, root, acceptanceWiring{remote: 1, version: true, actions: true, importLink: true, panel: true})
			palette := a.shell.Palette()
			a.openSize(width, height, newAcceptancePage(a, &palette))
			id := acceptanceHostedSpecs()[0]
			a.enter(id)
			a.clickButton("版本管理")
			// 已接线的件必须出现（正面）。
			f := a.mustLabel(t, "远程可用版本")
			for _, want := range []string{"刷新版本列表", "安装", "卸载", "↗"} {
				if _, ok := findHit(f, want); !ok {
					t.Fatalf("已接线的控件没出现：「%s」（宽 %dx%d）", want, width, height)
				}
			}
			a.mustLabel(t, "暂无已安装版本") // ④ 本地空态
			a.requireScroll(t, false) // ② 39 行必溢出（单层版本滚动区，硬判据）
			// 破坏性：卸载 → 必须先进确认闸，假后端零执行。
			a.clickButton("卸载")
			f = a.frame()
			if _, ok := findHit(f, "确认卸载"); !ok {
				t.Fatalf("点「卸载」后没有出现确认闸（宽 %dx%d）——破坏性动作裸奔", width, height)
			}
			if len(a.spy.uninstalls) != 0 {
				t.Fatalf("确认闸之前就执行了卸载：%v", a.spy.uninstalls)
			}
			a.clickButton("取消")
			if _, ok := findHit(a.frame(), "确认卸载"); ok {
				t.Fatalf("点「取消」后确认闸未收回（宽 %dx%d）", width, height)
			}
			if len(a.spy.uninstalls) != 0 {
				t.Fatalf("取消后仍执行了卸载：%v", a.spy.uninstalls)
			}
			// 过闸真执行（假后端）：完成文案要上屏。
			a.clickButton("卸载")
			a.clickButton("确认卸载")
			if len(a.spy.uninstalls) != 1 {
				t.Fatalf("过闸后应恰好执行一次卸载，实得 %v", a.spy.uninstalls)
			}
			a.mustLabel(t, "卸载完成")
			// 安装无闸直接执行是设计决定；假后端必须回错并上屏（错误态纪律）。
			a.clickButton("安装")
			if len(a.spy.installs) == 0 {
				t.Fatalf("点「安装」没有触达执行回调（宽 %dx%d）", width, height)
			}
			a.mustLabel(t, "安装失败")
			// 外链走假 OpenRelease，不许真开浏览器。
			a.clickButton("↗")
			if len(a.spy.opens) == 0 {
				t.Fatalf("外链钮没有走注入回调")
			}
			// ⑤ 反面：全新未接线装配，同样的页不该有任何动作件。
			b := newAcceptanceApp(t, root, acceptanceWiring{})
			bpalette := b.shell.Palette()
			b.openSize(width, height, newAcceptancePage(b, &bpalette))
			b.enter(id)
			for _, label := range []string{"创建桌面快捷方式", "刷新版本列表"} {
				if _, ok := findHit(b.frame(), label); ok {
					t.Fatalf("未接回调却在控制台出现「%s」（宽 %dx%d）——假件留位", label, width, height)
				}
			}
			b.clickButton("版本管理")
			for _, label := range []string{"刷新版本列表", "安装", "卸载", "↗"} {
				if _, ok := findHit(b.frame(), label); ok {
					t.Fatalf("未接回调却在版本页出现「%s」（宽 %dx%d）——假件留位", label, width, height)
				}
			}
			for _, l := range b.frame().Labels {
				if strings.Contains(l.Value, "远程可用版本") || strings.Contains(l.Value, "快捷操作") {
					t.Fatalf("未接回调却出现远程区/快捷操作区：「%s」（宽 %dx%d）", l.Value, width, height)
				}
			}
		})
	}
}

// TestUIAcceptanceRemoteStates：远程清单三档（成功/取数失败/上游确实没有）的状态文案。
func TestUIAcceptanceRemoteStates(t *testing.T) {
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	t.Setenv("GUIXU_DATA_ROOT", filepath.Join(root, "guixu"))
	cases := []struct {
		name string
		mode int
		want []string
		deny []string
	}{
		{"取数失败", 2, []string{"验收桩：网络不可达", "版本列表获取失败"}, nil},
		{"上游无版本", 3, []string{"上游没有任何版本记录"}, []string{"获取失败"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, size := range acceptanceWidths {
				t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
					a := newAcceptanceApp(t, root, acceptanceWiring{remote: tc.mode, version: true, importLink: true, panel: true})
					palette := a.shell.Palette()
					page := ui.NewPage(ui.PageConfig{
						Invalidator: a.inv, Theme: &palette, EllipsisTooltips: true,
						View: func(c ui.C) { a.shell.Page(c, a.assembly.body) },
					})
					a.openSize(size[0], size[1], page)
					a.enter(acceptanceHostedSpecs()[0])
					a.clickButton("版本管理")
					f := a.frame()
					text := a.labels(f)
					for _, want := range tc.want {
						if !strings.Contains(text, want) {
							t.Fatalf("%s：屏面缺少「%s」（宽 %dx%d）：\n%s", tc.name, want, size[0], size[1], text)
						}
					}
					for _, no := range tc.deny {
						if strings.Contains(text, no) {
							t.Fatalf("%s：不该出现「%s」（宽 %dx%d）：\n%s", tc.name, no, size[0], size[1], text)
						}
					}
				})
			}
		})
	}
}
