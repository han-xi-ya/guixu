// Command guixu 是归墟的可执行入口。
//
// 两种形态：
//
//	guixu            开主窗口
//	guixu <子命令>   命令行（install/update/status/start/stop…，跑 guixu help 看全表）
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	vivaui "github.com/vivaui/viva/ui"

	"guixu/assets"
	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/ledger"
	gxwindows "guixu/internal/platform/windows"
	"guixu/internal/platform/windows/procexec"
	"guixu/internal/platform/windows/singleinstance"
	"guixu/internal/platform/windows/systemtools"
	"guixu/internal/selfupdate"
	"guixu/internal/spec"
	"guixu/internal/ui"
	wx "guixu/internal/wechat"
)

// Version 是发布版本号。发布构建用 -ldflags "-X main.Version=vX.Y.Z" 注入，
// 「设置 → 关于与更新」与 CLI 自述都读它；裸 go build 得到 dev。
var Version = "dev"

// copyright 是"关于"页的版权署名。放在装配层而非界面包：
// 运行时包的零依赖判据（legacy-free-runtime）扫的是引擎/界面等目录，
// 署名是数据，由这里注入 ui.SettingsPanel.Copyright 上屏。
const copyright = "Copyright © 2026 hanxi · 归墟（guixu）"

// repoURL 是项目主页；关于页展示，用户报问题/取新版都从这里走。
const repoURL = "https://github.com/han-xi-ya/guixu"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "guixu:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	gxwindows.AttachParentConsole() // GUI 与 CLI 都接回父控制台，保留退出错误诊断。
	if len(args) == 0 {
		return runGUI()
	}
	switch args[0] {
	case "export-ledger":
		return runExportLedger(args[1:])
	case "import-ledger":
		return runImportLedger(args[1:])
	case "install":
		return runInstall(args[1:])
	case "uninstall":
		return runUninstall(args[1:])
	case "update":
		return runUpdate(args[1:])
	case "selfupdate":
		return runSelfUpdate(args[1:])
	case "upgrade-all":
		return runUpgradeAll(args[1:])
	case "prune":
		return runPrune(args[1:])
	case "start":
		return runStart(args[1:])
	case "stop":
		return runStop(args[1:])
	case "status":
		return runStatus(args[1:])
	case "versions":
		return runVersions(args[1:])
	case "mcp":
		return runMCP(args[1:])
	case "check":
		return runCheck()
	case "spec":
		return runSpec(args[1:])
	case "-h", "--help", "help":
		usage()
		return nil
	default:
		usage()
		return fmt.Errorf("未知命令 %q", args[0])
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, "guixu — 归墟 %s\n", Version)
	fmt.Fprintln(os.Stderr, `
用法：
  guixu                     开主窗口
  guixu mcp                 无头 stdio MCP server（只读两工具：托管实况 / 局域网发现）
  guixu check               跑地基判据（规矩的机械保证）
  guixu spec [id]           看已登记 spec 的差异面（含动作台账）；不给 id 则列全部

  guixu install <id> [版本]  从上游自己装（取数 → 官方摘要校验 → 解包 → 落位 → 记账）
                            版本留空 = 装上游最新；只装带官方摘要的发布（无摘要不装；
                            登记了「官方摘要只发 MD5」特例位的家按官方 MD5 校验，落账记实测 SHA-256）
    --dry-run               只看计划（版本、资产、字节数、官方摘要），不写盘
    --set-active            装完认定它为生效版本
    --variant slim|standalone  选择精简版或独立版（默认自动选择）
    --switch-variant        切换指定已安装版本的安装包，只替换主程序，保留随行数据
    --keep-zip              保留下载下来的 zip（默认装完即删）

  guixu uninstall <id> <版本> [--root 目录]    默认只预览；--confirm <id>@<版本> 才执行

  guixu update <id>         查上游有没有比生效版本更新的版本

  guixu selfupdate          给归墟自己升级：从发布仓库取最新正式版，逐字节校验
                            官方摘要后替换自身；**不自动重启**，下次启动即新版
    --dry-run               只打计划（目标版本、资产名、字节数、官方摘要），不下载不写盘

  guixu upgrade-all [选项]  【一键升级】对已托管的多家批量查上游并升级，
                            每家仍走完整装链（官方摘要 + 落位校验，批量不降）；
                            逐条如实报，部分失败退非零
    --dry-run               只列计划（当前→目标），不下载不写盘
    --id <标识>             只升这一家（可重复；默认 = 账本里全部已托管的家）
    --root <目录>           归墟数据根

  guixu prune [选项]        【旧版清理】以生效版本为保留锚，列出（默认）或删除
                            其余非生效旧版；没有生效锚的家整家不动。
                            删除走卸载同一口径：只删托管版本目录，不碰外部共享数据
    --id <标识>             只清这一家（可重复；默认 = 账本里全部已托管的家）
    --confirm               确认执行删除（默认只预览占用明细，一字节不删）
    --dry-run               显式预览（与 --confirm 互斥）
    --root <目录>           归墟数据根

  guixu start <id> [版本]    起**归墟自己落位里**的那份（版本留空 = 认定的生效版本）
                            Piik 只接受当前生效版本，不切版；本机服务在前台监听 127.0.0.1:8787
                            就绪后自动打开管理页；在启动终端按 Ctrl+C 停止，不支持 guixu stop piik（包括 --force）
  guixu stop <id> [--force]  停它。默认只走优雅关闭；关不掉会如实报错，
                            --force 才是强杀（代表你已经确认）
  guixu status <id>         报实况：生效版本、落位、进程在不在跑、账实漂移

  guixu export-ledger --out <文件> [--root 目录] [--quiet]
                            【防丢备份】把归墟自己的账导出成 JSON 快照：
                            每条带来源与摘要（沿用 install-receipt 口径），
                            数据根内的路径记成 <root>/相对，跨机可重定位
  guixu import-ledger --in <文件> [--root 目录] [--dry-run | --apply]
                            从快照恢复账本。默认只预览差异，**不写盘**；
                            --apply 才写，且只补缺不覆盖：
                            与现有账冲突之处保留现有并逐条列出`)
}

// runSpec 打印已登记 spec 的六面数据。
//
// 这是"加一家只填数据"的可观测面：引擎与界面都不认识具体软件，
// 但机主能直接看到每一家填了什么、填得对不对。
func runSpec(args []string) error {
	all := spec.All()
	if len(all) == 0 {
		fmt.Println("还没有登记任何 spec。")
		return nil
	}
	// 指了 id 就只看那一家；**找不到就明说**，不许静默列成空（红线 A1）。
	if len(args) > 0 {
		s, ok := spec.Get(args[0])
		if !ok {
			return fmt.Errorf("没有登记 spec %q（当前已登记 %d 家）", args[0], len(all))
		}
		printSpec(s)
		return nil
	}
	fmt.Printf("已登记 spec：%d 家\n\n", len(all))
	for _, s := range all {
		printSpec(s)
		fmt.Println()
	}
	return nil
}

// printSpec 把一份 spec 的六面打成可读文本。
func printSpec(s spec.Spec) {
	fmt.Printf("%s (%s)\n", s.NameCN, s.ID)
	fmt.Printf("  分类     %s\n", s.Category)
	fmt.Printf("  说明     %s\n", s.Description)
	fmt.Printf("  来源     %s %s/%s\n", s.Source.Kind, s.Source.Owner, s.Source.Name)
	fmt.Printf("  资产     %s (%s)\n", s.Asset.Pattern, s.Asset.Kind)
	if s.Asset.DotNetDesktopPattern != "" {
		fmt.Printf("           检测到 .NET %d 桌面运行时则优先使用 %s\n", s.Asset.DotNetDesktopMajor, s.Asset.DotNetDesktopPattern)
	}
	fmt.Printf("  落位     前缀=%q 锚点=%s 根目录=%v\n",
		s.Layout.TreePrefix, s.Layout.Anchor, s.Layout.AnchorAtRoot)
	fmt.Printf("  进程     exe=%s 窗口类=%s 信使=%s\n",
		s.Process.Exe, s.Process.WindowClass, s.Process.Messenger)
	if s.Process.QuitPipe != "" {
		fmt.Printf("           优雅退出管道=%s\n", s.Process.QuitPipe)
	}
	if s.MCP != nil {
		fmt.Printf("  MCP      服务=%s 键名=%s 参数=%s\n",
			s.MCP.Exe, s.MCP.Name, strings.Join(s.MCP.Args, " "))
	}
	if s.Process.DataRelocate != "" {
		fmt.Printf("           配置=%s\n", s.Process.DataRelocate)
	}
	fmt.Printf("  更新     通道=%s 官方摘要=%t\n",
		strings.Join(s.Update.Channels, ","), s.Update.RequireOfficialDigest)
	fmt.Printf("  怪癖     %s\n", quirksOf(s))
	// 动作台账也打出来 —— 早先命令行只打六面、把动作面藏着，
	// 于是"这两颗按钮到底声明了什么"只能去读源码或开 GUI 才知道。
	if len(s.Actions) == 0 {
		fmt.Printf("  动作     —（这家没有可编程动作，界面不画按钮）\n")
	} else {
		fmt.Printf("  动作     %d 个\n", len(s.Actions))
		for _, a := range s.Actions {
			proof := "无复探窗 ⇒ 只能尽力投递，不谎报送达"
			if a.ProofClass != "" {
				proof = "复探 " + a.ProofClass + " 出现才算送达"
			}
			focus := ""
			if a.FocusProof {
				focus = "，送达后置前"
			}
			fmt.Printf("           ▸ %s（%s）cmd=%d %s%s\n",
				a.Label, a.Verb, a.CommandID, proof, focus)
		}
	}
}

// quirksOf 把怪癖位翻成人话。只做表现层翻译，不含任何具体软件名。
func quirksOf(s spec.Spec) string {
	var out []string
	q := s.Quirks
	if q.Elevate {
		out = append(out, "需管理员运行")
	}
	if q.SingleInstanceGlobal {
		out = append(out, "全局单实例")
	}
	if q.SelfUpdateConflicts {
		out = append(out, "自更新打架")
	}
	if q.ExternalInstances {
		out = append(out, "外部实例可接管")
	}
	if q.DataRelocate {
		out = append(out, "数据改道")
	}
	if q.MSIX {
		out = append(out, "MSIX 包")
	}
	if q.PreserveVersionData {
		out = append(out, "数据随版本，卸载前须备份并移走")
	}
	if q.MD5OnlyDigest {
		out = append(out, "官方摘要只发 MD5（弱一档特例位）")
	}
	if len(out) == 0 {
		return "—"
	}
	return strings.Join(out, "、")
}

// runGUI 开主窗口。
//
// 屏面上显示的是 `import` 读出来的那份账 —— 界面与命令行**共用同一个数据源**，
// 不许界面另读一套。
type softwarePage struct {
	id, title, category string
	view                func(vivaui.C)
}

func runGUI() error {
	// 声明式 UI 每帧都在造小垃圾：默认 GOGC=100 会让堆在"活体×2"的高水位
	// 趴着，工作集观感只涨不消。软顶 96MB + 更早回收，把还回去的节奏提上来。
	debug.SetMemoryLimit(96 << 20)
	debug.SetGCPercent(60)
	// 自更新的启动清理：上次替换暂存的 <exe>.old（旧映像随旧进程退出才松手，
	// 此刻删得动）。删不动也不碍事——静默跳过，下次启动再试。
	if exe, err := os.Executable(); err == nil {
		selfupdate.Cleanup(exe)
	}
	// **先抢单实例锁**：`Global\guixu-single` 这个形状早就定好了，
	// 但一直没接进运行体 —— 意味着双击两次就开两个归墟，
	// 两个界面各自读一份账、各自投一套命令，正是"账实说不清"的成因。
	// 抢不到就**明确报错退出**，不许静默开第二个（也不许假装"已把第一个唤到前台"——
	// 跨实例通信没实现，说那就是谎报）。
	// 唯一的例外是自更新重启的交接实例（带 RelaunchEnv 标记）：旧进程正在退出，
	// 直接判"另一份在跑"会让新实例秒退、两头都没窗口——这种实例对锁等 ≤5 秒。
	var lock *singleinstance.Lock
	var err error
	if os.Getenv(selfupdate.RelaunchEnv) != "" {
		lock, err = singleinstance.AcquireWait(singleinstance.Name, 5*time.Second)
	} else {
		lock, err = singleinstance.Acquire(singleinstance.Name)
	}
	if err != nil {
		return fmt.Errorf("无法启动归墟：%w", err)
	}
	defer lock.Release()

	root := dataroot.Root()
	for _, id := range [...]string{spec.AppPiik, spec.FeatureWechat, spec.FeatureFileshare} {
		if err := dataroot.MigrateFeatureData(root, id); err != nil {
			return fmt.Errorf("%s 数据未搬完：%w", id, err)
		}
	}
	// motty 已从 junction(E 盘 bundle)改回软件默认 %APPDATA%\motty(C 盘):一次性迁回旧数据,
	// 失败不阻断启动(下次再试,保守不覆盖)。
	if err := migrateMottyProfile(root); err != nil {
		fmt.Fprintln(os.Stderr, "motty 数据迁移未完成，下次启动再试：", err)
	}

	m := ui.NewModel()
	// 内置 TaskbarTB 的落位搬家（2026-12-16 裁定）：老释放位挪进落位树。
	// 结果按封闭词表记行日志（不写路径与诊断原文），失败另打 stderr，
	// 专属页的后续动作会再把同一件事如实报给机主。
	taskbarPlacementStartup(root)
	// **装配层注入动作执行器**：UI 不 import engine（依赖方向判据）。
	runAction := func(softwareID, verb string) (bool, string) {
		s, ok := spec.Get(softwareID)
		if !ok {
			return false, "软件未登记"
		}
		p := engine.LocalProcess{}
		// 命令行型动作（如 sniplite 的 capture）不需要在场实例，也不该被
		// "先找到消息窗"这道闸拦住 —— 它自己会转发/冷启动。
		if a, ok := engine.ActionByVerb(s, verb); ok && len(a.LaunchArgs) != 0 {
			r := p.Trigger(s, verb, 0)
			return r.OK(), r.String()
		}
		instances, err := p.Instances(softwareID)
		if err != nil {
			return false, err.Error()
		}
		pid, err := actionTarget(instances, s.Quirks.ExternalInstances)
		if err != nil && len(instances) != 0 {
			return false, err.Error() // 身份不明/多个实例：如实报，不猜投递对象
		}
		// 零实例 ⇒ pid=0，交给 Trigger 就地冷启动后再投（点了就要有结果）。
		r := p.Trigger(s, verb, pid)
		return r.OK(), r.String()
	}
	m.SetActionRunner(runAction)
	stopKeys, err := startConfiguredHotkeys(dataroot.Root(), runAction)
	if err != nil {
		return fmt.Errorf("全局热键未启用：%w", err)
	}
	defer stopKeys()
	invalidator := new(vivaapp.Invalidator)
	wireVersionActions(m, invalidator)
	wireHostedVersions(m, invalidator)
	wireWorkbenchUpdates(m, invalidator)
	// AskBeforeKill 接线：prefs 指针稍后由设置页创建时回填（AsksBeforeKill 对 nil receiver 返回"问"，未接线也安全）。
	var hostedKillPrefs *ledger.Prefs
	wireHostedProcess(m, invalidator, func(id string) bool { return hostedKillPrefs.AsksBeforeKill(id) })
	stopPresence := watchPresence(m, invalidator)
	defer stopPresence()
	wireImportLink(m, invalidator)
	remoteHost := engine.DefaultHost()
	m.SetRemoteLoader(func(id string, deliver func(ui.RemoteVersions)) {
		go func() {
			r := remoteVersions(remoteHost, id)
			invalidator.Post(func() { deliver(r) })
		}()
	})
	if all := spec.All(); len(all) != 0 {
		m.Select(all[0].ID)
	}

	// 三页路由的骨架：侧栏 + 页切换 + 主题档 + 键盘（Esc / Ctrl+K）。
	shell := ui.NewShell()
	nav := make([]ui.NavItem, 0, len(spec.All()))
	for _, s := range spec.All() {
		if s.Hidden {
			continue // 不上屏的家（如内置 TaskbarTB 的落位登记）不占侧栏，页面由功能页名录给
		}
		nav = append(nav, ui.NavItem{ID: s.ID, Label: s.NameCN, Category: s.Category})
	}
	appLife, stopTools := context.WithCancel(context.Background())
	termPage := newTerminalPage(appLife, invalidator, savedTerminalEnvironment)
	defer func() { stopTools(); termPage.shutdown() }()
	m.SetApplicationConsole(spec.AppPiik, piikConsole(appLife, invalidator))
	m.AddConsolePanel("crossdesk", crossdeskControls(appLife, invalidator))
	m.AddConsolePanel(spec.AppMarkeron, markeronControls(appLife, invalidator))
	// 自带 MCP 服务形态的家（spec.MCP 非空）统一挂"接入 AI 客户端"卡——
	// 接线表只读数据，不写死软件名（红线 F7）。
	for _, hs := range spec.All() {
		if hs.MCP != nil && hs.MCP.HostScoped {
			m.AddConsolePanel(hs.ID, scopedMCPControls(hs, invalidator))
			continue
		}
		if hs.MCP != nil {
			m.AddConsolePanel(hs.ID, mcpAttachControls(hs))
		}
	}
	wheel := newWheelPage(dataroot.Root(), invalidator)
	wheel.dark = shell.Dark
	defer wheel.close()
	settings := ui.NewSettings(dataroot.Root())
	settings.Version = Version     // 关于页与 CLI 自述同一来源
	settings.Copyright = copyright // 版权署名（装配层注入，见其注释）
	settings.Repo = repoURL        // 关于页仓库地址
	settings.OnOpenRepo = procexec.OpenRelease
	settings.OnCheckUpdate = selfUpdateCheck
	wireSelfUpdate(settings, func() { _ = lock.Release() })
	// 系统通知开关在 UI 线程改、监听协程读：用原子量传递，避免跨线程裸读 Prefs。
	notifyPref := new(atomic.Bool)
	notifyPref.Store(settings.Prefs.Notify)
	bg := new(windowBackground)
	// 微信 ClawBot：账号账与受管附件目录都在数据根；监听随窗口起停。
	wxSvc := wx.NewService(
		wx.NewStore(filepath.Join(root, "state", spec.FeatureWechat+".json")),
		dataroot.FeatureDataDirIn(root, spec.FeatureWechat),
	)
	wxSvc.OpenFile = procexec.OpenFile
	wxSvc.RevealFile = procexec.RevealFile
	wxSvc.DownloadsDir = func() string {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		return filepath.Join(home, "Downloads")
	}
	wxSvc.OnUpdate = func() { invalidator.Invalidate() }
	// 入站消息在后台（收进托盘/最小化/失去焦点）且通知开关打开时发系统气泡。
	wxSvc.OnInbound = func(m wx.InboundMessage) {
		sendWechatNotification(wxSvc, notifyPref.Load(), bg, m)
	}
	wxSvc.Start()
	go func() {
		<-appLife.Done()
		wxSvc.StopAll()
		fileshareShutdown()
	}()
	hostedKillPrefs = settings.Prefs // 强杀确认闸的"不再询问"名单与设置页同源同指针，改动即时生效
	// 页表与正文路由与验收测试同源（special_pages.go）。
	assembly := assembleSpecialPages(appLife, m, settings, shell, invalidator, func(id string, pageLife context.Context) func(vivaui.C) {
		switch id {
		case spec.FeatureQuickwheel:
			return wheel.view
		case spec.FeatureTaskbarTB:
			return newTaskbarView(dataroot.Root(), invalidator)
		case spec.FeatureNettest:
			return newNetworkView(invalidator)
		case spec.FeatureSpeedtest:
			return newSpeedtestView(invalidator, pageLife, true)
		case spec.FeatureLan:
			return newLANView(invalidator)
		case spec.FeaturePublicIP:
			return newIPView(invalidator)
		case spec.FeatureWiFi:
			return newWifiView(pageLife, invalidator) // Wi-Fi 页（含缓存密码）离开即弃，见 assembleSpecialPages。
		case spec.FeaturePortKill:
			// AskBeforeKill 接线：与设置页共享同一枚 prefs 指针，开关即时生效；
			// 默认（名单里没有 portkill）= 照问，确认闸不旁落。
			return newPortReleaseView(invalidator, func() bool { return settings.Prefs.AsksBeforeKill(spec.FeaturePortKill) })
		case spec.FeaturePortscan:
			return newPortScanView(invalidator)
		case spec.FeatureFileshare:
			return newFileshareView(invalidator)
		case spec.FeatureSysInfo:
			return newSystemReportView(invalidator)
		case spec.FeatureEnvCheck:
			return newEnvironmentView(invalidator, func() { shell.Select(spec.FeatureAICLI, ui.PageHosted) })
		case spec.FeatureAICLI:
			return newAICLIView(invalidator, func(id, name string) {
				termPage.pick(id, name, func() { shell.Select(spec.FeatureTerminal, ui.PageHosted) })
			})
		case spec.FeatureTerminal:
			return termPage.view
		case spec.FeatureJSON:
			return newJSONView()
		case spec.FeatureQRCode:
			return newQRCodeView()
		case spec.AppFrpc:
			return frpcPage(pageLife, invalidator, dataroot.Root())
		case spec.FeatureWechat:
			return wechatPage(invalidator, wxSvc)
		case spec.FeatureWSL:
			return newWslWorkspace(invalidator)
		}
		return nil
	})
	specialPages := assembly.pages
	for _, page := range specialPages {
		item := ui.NavItem{ID: page.id, Label: page.title, Category: page.category}
		nav = append(nav, item)
		m.AddApplicationPage(item)
	}
	if err := shell.SetNav(nav); err != nil {
		return fmt.Errorf("无法加载导航：%w", err)
	}
	shell.OnPalette = func() {
		shell.GoTo(ui.PageHome)
		m.FocusWorkbenchSearch()
	}
	wireAutostart(settings)
	wireSelfLink(settings)
	settings.StorageInvalidate = invalidator.Invalidate
	settings.PostSystemResult = func(fn func()) { invalidator.Post(fn) }
	settings.OnOpenSystemTool = systemtools.Open
	settings.OnOpenDataDir = procexec.OpenDirectory
	// 托管页「数据目录」页签：路径由装配层按声明表展开，打开复用 procexec，用途走 describe 表。
	m.SetHostedDataDirs(hostedDataDirsProvider)
	m.OnOpenHostedDir = procexec.OpenDirectory
	m.SetHostedDataDescribe(hostedDataDescribe)
	// 账本备份/恢复与只读预检不进设置页（机主 2026-12-11 裁定：存储页只留目录树）——
	// 能力仍在 CLI：guixu export-ledger / import-ledger / check。
	defer shell.CloseAppearance()
	if err := shell.ApplyAppearance(settings.Prefs); err != nil {
		return err
	}
	settings.OnPrefsChanged = func(p *ledger.Prefs) {
		if err := shell.ApplyAppearance(p); err != nil {
			settings.PrefsErr = err.Error()
		}
		notifyPref.Store(p.Notify)
		invalidator.Invalidate()
	}
	palette := shell.Palette()
	stop := vivaapp.WatchSystemAppearance(invalidator.Invalidate)
	defer stop()

	icon, err := assets.WindowIcon()
	if err != nil {
		return fmt.Errorf("读取嵌入的窗口图标失败：%w", err)
	}
	config := vivaapp.Config{
		Title:  "归墟 guixu",
		Icon:   icon,
		Width:  1200,
		Height: 780,
		Web:    &termPage.web,
		OnWake: func() {
			page, id := shell.Selection()
			termPage.pump(page == ui.PageHosted && id == spec.FeatureTerminal)
		},
		OnClosed: termPage.cancelRuns,
	}
	wasTerminal := false
	return runPreferenceWindow(settings, shell, config, vivaui.PageConfig{Theme: &palette, Invalidator: invalidator, EllipsisTooltips: true, View: func(c vivaui.C) {
		if shell.SyncPalette(&palette) {
			invalidator.Invalidate()
		}
		shell.Page(c, assembly.body)
		page, id := shell.Selection()
		isTerminal := page == ui.PageHosted && id == spec.FeatureTerminal
		if isTerminal && !wasTerminal {
			termPage.checkProfiles()
		}
		wasTerminal = isTerminal
	}}, bg)
}

func remoteVersions(host *engine.Host, id string) ui.RemoteVersions {
	s, ok := spec.Get(id)
	if !ok {
		return ui.RemoteVersions{FetchErr: "软件未登记，无法确定发布源"}
	}
	list, err := host.ListRemote(s)
	if err != nil {
		return ui.RemoteVersions{FetchErr: err.Error()}
	}
	return ui.RemoteVersions{
		Rows: rowsToUI(list.Rows), Source: list.Source, FetchErr: list.Err,
		FetchedAt: list.FetchedAt, FromCache: list.FromCache, Notice: list.Notice,
	}
}

// runExportLedger 把归墟自己的账导出成可重定位的 JSON 快照（防丢）。
//
// 账坏了就拒绝导出（红线 A2）：备份的底线是"导出的东西能救回来"。
func runExportLedger(args []string) error {
	var out, root string
	quiet := false
	vals := map[string]*string{"--out": &out, "--root": &root}
	bools := map[string]*bool{"--quiet": &quiet}
	if _, err := parseArgs(args, vals, bools); err != nil {
		return err
	}
	if out == "" {
		return fmt.Errorf("export-ledger 需要 --out <文件>（跑 guixu 看用法）")
	}
	dest, err := resolveLedgerRoot(root)
	if err != nil {
		return err
	}
	b, err := ledger.ExportBackup(dest)
	if err != nil {
		return err
	}
	if err := b.Save(out); err != nil {
		return err
	}
	houses, takeovers := b.Counts()
	if !quiet {
		for _, line := range b.DetailLines() {
			fmt.Println("  " + line)
		}
	}
	fmt.Printf("已导出快照 %s：%d 家 / %d 条落位记录（来源根 %s）\n", out, houses, takeovers, b.SourceRoot)
	if gaps := b.ReceiptGaps(); len(gaps) > 0 {
		fmt.Printf("  装机凭据缺口 %d 条（如实记录，不遮掩）：\n", len(gaps))
		for _, g := range gaps {
			fmt.Println("  · " + g)
		}
	}
	return nil
}

// runImportLedger 从快照恢复账本：**默认只预览，--apply 才写；只补缺，不覆盖**。
//
// 写盘走 WithOwnWrite（与接管写链同一把跨进程锁），并在锁内对着
// **当时最新的账**重算差异 —— 预览到确认之间账可能被人改过，
// 拿旧计划落盘等于替机主做了他没做的选择。
func runImportLedger(args []string) error {
	var in, root string
	dry, apply := false, false
	vals := map[string]*string{"--in": &in, "--root": &root}
	bools := map[string]*bool{"--dry-run": &dry, "--apply": &apply}
	if _, err := parseArgs(args, vals, bools); err != nil {
		return err
	}
	if in == "" {
		return fmt.Errorf("import-ledger 需要 --in <文件>（跑 guixu 看用法）")
	}
	if dry && apply {
		return fmt.Errorf("--dry-run（只看）与 --apply（写盘）互斥，二选一")
	}
	dest, err := resolveLedgerRoot(root)
	if err != nil {
		return err
	}
	b, err := ledger.LoadBackup(in)
	if err != nil {
		return err
	}
	fmt.Printf("读入快照 %s（%s 备自 %s）\n", in, b.CreatedAt, b.SourceRoot)

	if !apply {
		cur, err := ledger.ReadOwnLedger(dest)
		if err != nil {
			return err
		}
		plan, err := ledger.ApplyBackup(b, ledger.CloneOwnLedger(cur), dest)
		if err != nil {
			return err
		}
		for _, line := range plan.Lines() {
			fmt.Println("  " + line)
		}
		if dry {
			fmt.Println("  （dry-run：以上是将要补的，一个字节都没写）")
		} else {
			fmt.Println("  未写入：核对以上差异后加 --apply 才落盘（只补缺，不覆盖现有账）")
		}
		return nil
	}

	var wrote bool
	var plan *ledger.ImportPlan
	err = ledger.WithOwnWrite(dest, func(book *ledger.OwnLedger) error {
		p, err := ledger.ApplyBackup(b, book, dest)
		if err != nil {
			return err
		}
		plan = p
		if p.NothingToDo() {
			return nil
		}
		if err := book.Write(dest); err != nil {
			return err
		}
		wrote = true
		return nil
	})
	if err != nil {
		return err
	}
	for _, line := range plan.Lines() {
		fmt.Println("  " + line)
	}
	if !wrote {
		return nil
	}
	fmt.Printf("已按快照补全账本（冲突保留现有）：%s\n", ledger.OwnLedgerPath(dest))
	return nil
}

// resolveLedgerRoot 定住"这次动哪本账"：--root 优先，否则默认数据根；
// 两种写法的环境变量都展开（同 ledger.ResolveRoot 口径）。
func resolveLedgerRoot(root string) (string, error) {
	if root == "" {
		root = dataroot.Root()
	}
	return ledger.ResolveRoot(root)
}

// parseArgs 是命令行参数的共用解析（值选项 + 开关 + 位置参数）。
//
// 为什么自己写而不请 flag 包：本项目的用法是"子命令 + 混排选项"，
// flag 包在子命令后要新建 FlagSet 且默认行为（未知选项直接退出）与
// "未知选项必须报错并打用法"的口径不合。这里一条规则：**未知选项报错，
// 缺值报错**，绝不静默忽略（红线 A2 同族）。
func parseArgs(args []string, values map[string]*string, bools map[string]*bool) ([]string, error) {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			pos = append(pos, a)
			continue
		}
		if bp, ok := bools[a]; ok {
			*bp = true
			continue
		}
		vp, ok := values[a]
		if !ok {
			return nil, fmt.Errorf("未知选项 %q（跑 guixu 看用法）", a)
		}
		if i+1 >= len(args) {
			return nil, fmt.Errorf("%s 缺参数", a)
		}
		i++
		*vp = args[i]
	}
	return pos, nil
}

// hostFor 造一台指向指定数据根的装机执行体（--root 可覆盖）。
func hostFor(root string, keepZip bool) *engine.Host {
	h := engine.DefaultHost()
	if root != "" {
		h.OwnRoot = root
	}
	h.KeepZip = keepZip
	return h
}

// runInstall 从上游自己装 —— 归墟的主装链（取数 → 官方摘要 → 解包 → 落位 → 记账）。
func runInstall(args []string) error {
	var root, dummy, variant string
	var dry, setActive, keep, switchVariant bool
	vals := map[string]*string{"--root": &root, "--id": &dummy, "--variant": &variant}
	bools := map[string]*bool{"--dry-run": &dry, "--set-active": &setActive, "--keep-zip": &keep, "--switch-variant": &switchVariant}
	pos, err := parseArgs(args, vals, bools)
	if err != nil {
		return err
	}
	if dummy != "" {
		return fmt.Errorf("install 用位置参数给 id（guixu install <id> [版本]），--id 已不需要")
	}
	if len(pos) == 0 {
		return fmt.Errorf("install 需要软件标识（跑 guixu 看用法）")
	}
	id := pos[0]
	version := ""
	if len(pos) > 1 {
		version = pos[1]
	}
	s, ok := spec.Get(id)
	if !ok {
		return fmt.Errorf("%s 没有登记 spec —— 没有来源与资产匹配式就无从取数（差异只许在 internal/spec）", id)
	}
	h := hostFor(root, keep)
	h.SwitchVariant = switchVariant
	h.Variant = spec.PackageVariant(variant)
	plan, err := h.Install(s, version, dry)
	if err != nil {
		return err
	}
	fmt.Println(plan.String())
	fmt.Printf("  官方摘要 %s\n", plan.SHA256)
	if dry {
		fmt.Println("  （dry-run：以上是将要发生的事，没下载也没写盘）")
		return nil
	}
	fmt.Printf("  落位     %s（%d 个文件 / %s）\n", plan.To, plan.Files,
		engine.HumanBytes(plan.HostedBytes))
	fmt.Printf("  主程序   %s 自哈希 %s\n", plan.ExeRel, plan.ExeSHA256)
	if setActive {
		activate := func() error {
			return ledger.SetOwnActive(h.OwnRoot, id, plan.Version, "机主命令行 --set-active 认定")
		}
		if s.Quirks.SharedProfile != "" {
			activate = func() error { return engine.SelectLocalVersion(h.OwnRoot, id, plan.Version) }
		}
		if err := activate(); err != nil {
			return err
		}
		fmt.Printf("  已认定生效：%s\n", plan.Version)
		if n := repointHostedMCPAt(h.OwnRoot, id); n != "" {
			fmt.Println("  " + n)
		}
	}
	return nil
}

// runUpdate 查上游有没有比生效版本更新的版本。
func runUpdate(args []string) error {
	var root string
	pos, err := parseArgs(args, map[string]*string{"--root": &root}, map[string]*bool{})
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return fmt.Errorf("update 需要软件标识（跑 guixu 看用法）")
	}
	id := pos[0]
	h := hostFor(root, false)
	led, err := ledger.ReadOwnLedger(h.OwnRoot)
	if err != nil {
		return err
	}
	current := ""
	if e, ok := led.Entries[id]; ok {
		current = e.ActiveVersion
	}
	res, err := engine.Updater{H: h}.Check(id, current)
	if err != nil {
		return err
	}
	fmt.Printf("%s：当前生效 %s ⇒ %s", id, orNone(current), res.Kind)
	if res.Version != "" {
		fmt.Printf("（上游 %s）", res.Version)
	}
	if res.Reason != "" {
		fmt.Printf("：%s", res.Reason)
	}
	fmt.Println()
	// 检查失败/不支持要体现在退出码上，别让人以为"没更新"
	if res.Kind == engine.UpdateFailed {
		return fmt.Errorf("更新检查失败（不是没新版）：%s", res.Reason)
	}
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// runStart 起归墟自己落位里的那份。
func runStart(args []string) error {
	var root string
	pos, err := parseArgs(args, map[string]*string{"--root": &root}, map[string]*bool{})
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return fmt.Errorf("start 需要软件标识（跑 guixu 看用法）")
	}
	id := pos[0]
	version := ""
	if len(pos) > 1 {
		version = pos[1]
	}
	if id == spec.AppPiik {
		if len(pos) > 2 || (len(pos) == 2 && version == "") {
			return fmt.Errorf("用法：guixu start piik [版本] [--root 目录]")
		}
		return startPiikCLI(root, version)
	}
	p := engine.LocalProcess{}
	if root != "" {
		p.OwnRoot = root
	}
	// CrossDesk 便携版没有全局单实例锁：登录自启撞上别处已在跑的实例时，
	// 直接 p.Start 会再起一份（同路径判定只排同 exe，排不掉外部装的）。
	// 无显式版本时走 Presence + ControlCurrent，用生效版本身份认领已有实例。
	if id == "crossdesk" && version == "" {
		state, err := p.Presence(id)
		if err != nil {
			return err
		}
		if len(state.Instances) > 0 {
			fmt.Printf("%s 已在场（pid %d，%s），未启动第二份\n", id, state.Instances[0].Process.PID, state.Instances[0].Origin)
			return nil
		}
		if state.Active == "" {
			return fmt.Errorf("没有生效版本，请先在版本管理中安装并设为生效")
		}
		if err := p.ControlCurrent(id, state.Active, nil, false); err != nil {
			return err
		}
		time.Sleep(900 * time.Millisecond)
		if insts, ierr := p.Instances(id); ierr == nil && len(insts) > 0 {
			fmt.Printf("已起 %s（pid %d）\n", id, insts[0].PID)
			return nil
		}
		fmt.Printf("%s 已启动，但暂未回读到实例\n", id)
		return nil
	}
	if err := p.Start(id, version); err != nil {
		return err
	}
	// 起完**等一会儿再看现场**：这类全局单实例的软件，副本会在几百毫秒内
	// 把活交接给已在场的那份然后自灭（实测 airsnip ≈500ms，spec 的
	// SingleInstanceGlobal 位）。立刻报"已起"会把一次没留下进程的交接说成成功。
	time.Sleep(900 * time.Millisecond)
	insts, ierr := p.Instances(id)
	var ours, foreign []engine.Instance
	if ierr == nil {
		for _, x := range insts {
			if x.Ours {
				ours = append(ours, x)
			} else {
				foreign = append(foreign, x)
			}
		}
	}
	switch {
	case len(ours) > 0:
		fmt.Printf("已起 %s（pid %d，归墟自己落位的那份）\n", id, ours[0].PID)
	case len(foreign) == 1:
		fmt.Printf("%s 已启动过，但那份副本已退场：交接给了别处正在跑的 pid %d\n", id, foreign[0].PID)
		where := foreign[0].ExePath
		if !foreign[0].PathKnown {
			where = "路径读不到（权限不足），只能说不是归墟落位里的那份"
		}
		fmt.Printf("  在跑的这份属于：%s\n", where)
		fmt.Println("  这家的单实例锁是全局的（spec 已声明）—— 归墟管不到别人起的那份。")
		fmt.Println("  要让归墟真正接管：先停掉上面那份，再跑 guixu start " + id)
	default:
		fmt.Printf("%s 已启动过，但现在一个实例都没在场（起后立刻自灭了？）\n", id)
	}
	return nil
}

// runStop 停它；默认只走优雅路径。
func runStop(args []string) error {
	var root string
	force := false
	pos, err := parseArgs(args, map[string]*string{"--root": &root}, map[string]*bool{"--force": &force})
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return fmt.Errorf("stop 需要软件标识（跑 guixu 看用法）")
	}
	if pos[0] == spec.AppPiik {
		return fmt.Errorf("不会按名称或目录停止 Piik；请在启动它的终端按 Ctrl+C，或从原控制台停止")
	}
	p := engine.LocalProcess{}
	if root != "" {
		p.OwnRoot = root
	}
	if err := p.Stop(pos[0], force); err != nil {
		return err
	}
	fmt.Printf("已停止 %s\n", pos[0])
	return nil
}

// runStatus 报一家的实况：生效版本、落位、在不在跑、上游有没有新版。
//
// 为什么要有这一条：界面开一屏看不如命令行一行能核对 ——
// 而且"托管成没成"这件事必须由**现场**回答（生效版是什么、进程在不在），
// 不是由账上的字面回答（红线 B5）。
func runStatus(args []string) error {
	var root string
	pos, err := parseArgs(args, map[string]*string{"--root": &root}, map[string]*bool{})
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return fmt.Errorf("status 需要软件标识（跑 guixu 看用法）")
	}
	id := pos[0]
	s, ok := spec.Get(id)
	if !ok {
		return fmt.Errorf("%s 没有登记 spec", id)
	}
	p := engine.LocalProcess{}
	if root != "" {
		p.OwnRoot = root
	}
	led, err := ledger.ReadOwnLedger(p.Root())
	if err != nil {
		return err
	}
	e := led.Entries[id]
	if e == nil || len(e.Versions) == 0 {
		fmt.Printf("%s：未托管（跑 guixu install %s 从上游装）\n", id, id)
		return nil
	}
	fmt.Printf("%s（%s）\n", s.NameCN, id)
	fmt.Printf("  生效     %s\n", orNone(e.ActiveVersion))
	fmt.Printf("  已托管   %s\n", strings.Join(e.Versions, ", "))
	for _, v := range e.Versions {
		dir, derr := engine.OwnCatalog{Root: p.OwnRoot}.InstalledPath(id, v)
		state := "落位缺失"
		if derr == nil {
			state = dir
		}
		fmt.Printf("  %s：%s\n", v, state)
		if rec, ok := e.Takeovers[v]; ok {
			fmt.Printf("        来源 %s · 摘要 %s · %d 个文件\n", e.KindOf(v),
				shorten(rec.ZipSHA256), rec.Files)
		}
	}
	pid, n := p.HostedPid(id)
	switch {
	case n == 0:
		fmt.Println("  进程     没在跑（按归墟自己的落位查的）")
	case n == 1:
		fmt.Printf("  进程     在跑（pid %d）\n", pid)
	default:
		fmt.Printf("  进程     有 %d 个实例在场，归墟不猜是哪一个\n", n)
	}
	if insts, ierr := p.Instances(id); ierr == nil {
		for _, x := range insts {
			if !x.Ours {
				where := x.ExePath
				if !x.PathKnown {
					where = "路径读不到"
				}
				fmt.Printf("  别处     pid %d 正在跑：%s\n", x.PID, where)
			}
		}
	}
	if w, ok := WakeSupport(s); ok {
		fmt.Printf("  唤窗     %s\n", w)
	}
	if len(e.Notes) > 0 {
		for _, nt := range e.Notes {
			fmt.Printf("  注       %s\n", nt)
		}
	}
	if d, derr := ledger.DriftOwn(p.Root()); derr == nil {
		for _, line := range d {
			if strings.HasPrefix(line, id+" ") || strings.HasPrefix(line, id+"：") {
				fmt.Printf("  漂移     %s\n", line)
			}
		}
	}
	return nil
}

// WakeSupport 把唤窗位的静态判定翻成人话（界面前置问，不留假钮）。
func WakeSupport(s spec.Spec) (string, bool) {
	w := engine.WakeSlot()
	if !w.CanWake(s.ID) {
		return "无通路（这类软件靠命令通道控制，界面不画唤窗钮）", true
	}
	return "有声明的可见窗通路", true
}

func shorten(h string) string {
	if len(h) < 12 {
		return "缺"
	}
	return h[:12] + "…"
}

// runVersions 列出这一家上游的全部版本，并标出归墟这边的状态。
//
// 这条命令存在的原因：机主点名"看不到远端其他版本列表"。
// 后端一直有这份数据，但 Candidates 的语义是"可装的候选"，
// 会把没摘要、没匹配资产、预发布的版本**静默丢掉** —— 装机该这么筛，
// 给人看不能这么筛：**出局必须带拒因**。
func runVersions(args []string) error {
	var root string
	pos, err := parseArgs(args, map[string]*string{"--root": &root}, map[string]*bool{})
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return fmt.Errorf("versions 需要软件标识（跑 guixu 看用法）")
	}
	id := pos[0]
	s, ok := spec.Get(id)
	if !ok {
		return fmt.Errorf("%s 没有登记 spec（没有来源与资产匹配式就无从列上游）", id)
	}
	h := hostFor(root, false)
	list, err := h.ListRemote(s)
	if err != nil {
		return err
	}
	// **取数失败与"上游没有版本"是两件事**，先按失败退出，不许打成空表（红线 A2）
	if list.Err != "" {
		return fmt.Errorf("远端不可达，无法列出 %s 的版本（这不等于『上游没有版本』）：%s",
			id, list.Err)
	}
	fmt.Printf("%s（%s）远端版本 · 取数于 %s%s\n", s.NameCN, list.Source, list.FetchedAt,
		staleMark(list.FromCache))
	if list.Notice != "" {
		fmt.Println(list.Notice)
	}
	fmt.Printf("%-16s %-13s %-11s %-11s %-8s %-13s %-9s %s\n",
		"版本", "状态", "大小", "发布", "架构", "落位", "可信度", "拒因/备注")
	for _, r := range list.Rows {
		state := r.StateText()
		if r.Running {
			state += "·在跑"
		}
		if r.Pre {
			state += "·预发布"
		}
		// 落位那一列把三件事并起来说：这版在归墟家里占多大、跑了多久、数据在哪
		hosted := orNone(r.InstallSizeText)
		if r.UptimeText != "" {
			hosted += " · 已跑 " + r.UptimeText
		}
		fmt.Printf("%-16s %-13s %-11s %-11s %-8s %-13s %-9s %s\n",
			r.Tag, state, orNone(r.SizeText), orNone(r.Published), orNone(r.ArchText),
			hosted, orNone(r.DigestText), orNone(r.BlockedNote))
	}
	if len(list.Rows) > 0 && list.Rows[0].DataDirText != "" {
		fmt.Printf("  数据目录：%s\n", list.Rows[0].DataDirText)
	}
	fmt.Printf("共 %d 行；装某一版：guixu install %s <版本>\n", len(list.Rows), id)
	return nil
}

// staleMark 把"清单来自旧缓存"标出来 —— 拿十分钟前的数据当"上游现状"是谎报。
func staleMark(fromCache bool) string {
	if fromCache {
		return "（清单来自旧缓存，上游此刻连不上）"
	}
	return ""
}
