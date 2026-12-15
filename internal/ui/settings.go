package ui

// 本文件是**设置页**：归墟自己的偏好 + 自己的家底 + 产品边界声明。
//
// # 三条硬口径（对齐全前端的纪律，见 docs/前端对齐清单.md §4）
//
//  1. 产品边界声明使用单源常量，以辅助文字呈现。
//  2. **没接线的按能力整件不画**，不是灰着留位（红线 A3）：
//     「打开数据目录」「只读预检」「检查更新」「开启/关闭自启」都是注入回调，
//     回调为 nil 时那颗钮**根本不存在**于屏面上。
//  3. **状态词永不互混**：自启的「读不到」≠「关」；预检的「账读不出来」≠「没装」；
//     检查更新的「远端不可达」「上游没有版本记录」「取到数据但无法比对」
//     三档一律**不给新旧结论**，绝不折成「已是最新」。
//
// # 依赖方向（判据 dependency-direction 守着）
//
// 本包不 import engine，也不 import platform —— 注册表、开目录、取数
// 一律由装配层（cmd）以回调注入；界面只负责把回读到的事实翻成一行话。

import (
	"fmt"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/mcp"
	"guixu/internal/mcpwizard"
	"guixu/internal/spec"
)

// BoundaryStatement 是设置页的产品边界声明。
//
// 单源：屏面画它、判据断言它，别处不许再抄一份（抄一份就会改一份漏一份）。
const BoundaryStatement = "仅安装通过校验的软件包，仅管理托管目录内的文件；不改系统主题或其他软件的数据。"

// ---------------------------------------------------------------- 配色

// record 把当前偏好落盘并回调装配层（改配色、开通知都走它）。
//
// 落盘失败必须在屏面上说清楚（红线 A2）：界面已经按新档位画了，
// 而文件没写成 —— 下次开机回到旧档，机主要知道是"没存住"而不是"没改"。
func (p *SettingsPanel) record() {
	err := p.Prefs.Write(p.Root())
	if err != nil {
		p.saved = "写入失败：" + err.Error() + "（本次更改未保存）"
	} else {
		p.saved = "已写入 " + ledger.PrefsPath(p.Root())
	}
	if p.OnPrefsChanged != nil {
		p.OnPrefsChanged(p.Prefs)
	}
}

// ---------------------------------------------------------------- 只读预检

// Preflight 是一次**只读**预检的结果：只做"账与现场对不对得上"的计数，
// 不写、不改、不删任何东西。
//
// 两个 Known 位是必须的：账读不出来与账里没有是两回事
// （红线 A2 + 状态词表纪律），一个 bool 混不住这两种事实。
type Preflight struct {
	// LedgerKnown 是"账读出来了"（false 时 Families 无意义）。
	LedgerKnown bool
	// DriftKnown 是"账实核对做成了"（false 时 Drift 无意义，也不许说"账实相符"）。
	DriftKnown bool
	// Families 是归墟自己的账里有几家。
	Families int
	// Drift 是"账有、盘上没有"的条数。
	Drift int
	// Err 是失败原文（空 = 没失败）。
	Err string
}

// Line 把预检结果压成**一行**（话术单源，屏面不许自己拼数字）。
func (p Preflight) Line() string {
	switch {
	case !p.LedgerKnown:
		return "只读预检失败：无法读取安装记录（" + p.Err + "），无法确认安装状态。"
	case !p.DriftKnown:
		return fmt.Sprintf("只读预检：已记录 %d 项软件；无法核对本地文件：%s",
			p.Families, p.Err)
	case p.Drift == 0:
		return fmt.Sprintf("只读预检：已记录 %d 项软件，安装异常 0 条。", p.Families)
	default:
		return fmt.Sprintf("只读预检：已记录 %d 项软件，安装异常 %d 条，详见托管页。",
			p.Families, p.Drift)
	}
}

// PreflightHome 读归墟自己的账算预检结论（**只读**，不改任何东西）。
//
// 默认实现放这儿，装配层直接 `OnPreflight: ui.PreflightHome` 接线即可。
func PreflightHome(root string) Preflight {
	led, err := ledger.ReadOwnLedger(root)
	if err != nil {
		return Preflight{Err: err.Error()}
	}
	out := Preflight{LedgerKnown: true, Families: len(led.Entries)}
	drift, err := ledger.DriftOwn(root)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	out.DriftKnown = true
	out.Drift = len(drift)
	return out
}

// ---------------------------------------------------------------- 开机自启

// AutostartTier 是自启回读的三档。
//
// **零值故意是「读不到」**：漏接线时屏面会说"未确认"，
// 而不是悄悄演成"机主关掉了自启"（把未知折成否，是最难查的一种谎）。
type AutostartTier int

const (
	// AutostartUnreadable 是没读到事实（注册表打不开、接口不给错误原文、装配层没接线）。
	AutostartUnreadable AutostartTier = iota
	// AutostartOff 是**读到了**"Run 值里没有归墟那一项"。
	AutostartOff
	// AutostartOn 是**读到了**自启项，指向哪个 exe 在视图里。
	AutostartOn
)

// Text 给这一档的一行话术（单源）。
func (t AutostartTier) Text() string {
	switch t {
	case AutostartOn:
		return "开"
	case AutostartOff:
		return "关"
	default:
		return "未确认"
	}
}

// AutostartView 是开机自启的回读结果，由装配层从平台层取来
// （界面不碰注册表 —— 依赖方向判据）。
type AutostartView struct {
	// Tier 是三档之一。
	Tier AutostartTier
	// Exe 是回读到的指向（仅 Tier==AutostartOn 时有意义）。
	Exe string
	// Raw 是回读到的原文（没解析出 Exe 时至少把原文摆出来，不许留空装作没有）。
	Raw string
	// Note 是"为什么读不到"的原文（平台层给得了就必须填，给不了就留空）。
	Note string
}

// Text 一句话说清自启现在是什么状态。
//
// 「读不到」这一档**绝不出现「关」字**，也不说"没开"：
// 未确认就是未确认（判据 TestAutostartUnreadableIsNotOff 卡这条）。
func (v AutostartView) Text() string {
	head := v.Tier.Text() // 档位词单源：读不到那一档永远只会说"未确认"
	switch v.Tier {
	case AutostartOn:
		switch {
		case v.Exe != "":
			return head + " · 指向 " + v.Exe
		case v.Raw != "":
			return head + " · 启动项值：" + v.Raw
		default:
			return head + " · 目标程序未知"
		}
	case AutostartOff:
		return head + " · 未检测到归墟启动项"
	default:
		if v.Note != "" {
			return head + " · 无法读取启动项状态：" + v.Note
		}
		return head + " · 无法读取启动项状态（原因未知）"
	}
}

// AutostartRead 把平台层回读的三样东西翻成三档视图（映射单源，装配层照它接线）。
//
// 口径：
//   - readErr 非空 → 读不到（**优先于 found**，失败不许折成没开）；
//   - found=true → 开，cmd 是指向；
//   - 都不成立 → 关（这是"确实读到了没有"，不是"读不出来"）。
//
// 注意现状：平台的 Command() 只返回 (原文, bool)，读失败与值不存在都落进 false，
// **区分不出第三档**。要真正显示"读不到"，平台层得把错误原文透出来；
// 透不出来之前，装配层该传 readErr（哪怕是一句"接口不区分失败与未设置"）。
func AutostartRead(cmd string, found bool, readErr string) AutostartView {
	switch {
	case readErr != "":
		return AutostartView{Tier: AutostartUnreadable, Raw: cmd, Note: readErr}
	case found:
		return AutostartView{Tier: AutostartOn, Exe: unquoteCmd(cmd), Raw: cmd}
	default:
		return AutostartView{Tier: AutostartOff}
	}
}

// unquoteCmd 只为显示把命令行外面那层引号去掉（**不做命令行解析**：
// 谁真要执行得自己按平台规则拆，界面拆出来的只用来读给人看）。
func unquoteCmd(cmd string) string {
	if len(cmd) >= 2 && cmd[0] == '"' {
		for i := 1; i < len(cmd); i++ {
			if cmd[i] == '"' {
				return cmd[1:i]
			}
		}
	}
	return cmd
}

// ---------------------------------------------------------------- 检查更新

// UpdateOutcome 是"检查更新"的六种结论之一。
//
// 六档做成表（updateLines）：话术只有一处定义，屏面与判据都从表里取。
// 后三档是**说不清**（拿不到新旧结论），一律不许折成「已是最新」（纪律 5）。
type UpdateOutcome int

const (
	// UpdateUnchecked 是还没查过（屏面上不画结论行）。
	UpdateUnchecked UpdateOutcome = iota
	// UpdateUpToDate 上游没有比现在更新的版本。
	UpdateUpToDate
	// UpdateAvailable 有新版，而且有能装的自身包。
	UpdateAvailable
	// UpdateNoSelfPackage 有新版，但没有匹配这台机器的归墟自身包。
	UpdateNoSelfPackage
	// UpdateEmptyRelease 上游**没有任何版本记录**（连上了、仓库是空的）。
	UpdateEmptyRelease
	// UpdateUnreachable 远端不可达（连不上，判不了）。
	UpdateUnreachable
	// UpdateUncomparable 取到了数据，却比对不出版本高低。
	UpdateUncomparable
)

// updateLine 是一档的话术。
type updateLine struct {
	tier    UpdateOutcome
	head    string // 一行标题（屏面上的结论）
	note    string // 一句说明（为什么是这个结论 / 下一步能做什么）
	verdict bool   // 能不能下新旧结论（false = 说不清，灰字，绝不演成正常）
}

// updateLines 是六档的表（**顺序即屏面顺序**，判据按它遍历）。
//
// 措辞的硬约束：除「已是最新」那一档外，任何一档的话术里都不许出现"已是最新"四个字
// —— 连"这不是已是最新"这种否定式也不行（判据按子串扫，机主扫屏也按子串认；
// 一句话里同时摆出结论与否定，读的人只剩"那到底最新没有"）。
var updateLines = []updateLine{
	{UpdateUpToDate, "已是最新", "当前版本与发布记录一致或更新。", true},
	{UpdateAvailable, "有可用更新", "点击下方「更新并重启」：取件后逐字节校验官方摘要，不符不落位、不重启。", true},
	{UpdateNoSelfPackage, "有更新，无适用安装包",
		"最新版本未提供适用于此设备的安装包。", true},
	{UpdateEmptyRelease, "上游没有任何版本记录",
		"仓库尚未发布版本，无法判断更新状态。", false},
	{UpdateUnreachable, "远端不可达，无法判断",
		"无法连接发布源，请检查网络、代理和仓库地址。", false},
	{UpdateUncomparable, "无法比较版本",
		"发布记录中的版本号格式无法识别。", false},
}

// UpdateTiers 是六档的清单（判据表驱动用；不含"还没查过"）。
func UpdateTiers() []UpdateOutcome {
	out := make([]UpdateOutcome, 0, len(updateLines))
	for _, l := range updateLines {
		out = append(out, l.tier)
	}
	return out
}

// lookup 在表里取一档（没登记的一律按"说不清"处理，不许落到「已是最新」）。
func (o UpdateOutcome) lookup() (updateLine, bool) {
	for _, l := range updateLines {
		if l.tier == o {
			return l, true
		}
	}
	return updateLine{head: "未知更新状态", note: "无法识别更新检查的结果。"}, false
}

// Text 是这一档的标题话术。
func (o UpdateOutcome) Text() string {
	l, _ := o.lookup()
	return l.head
}

// Note 是这一档的说明话术。
func (o UpdateOutcome) Note() string {
	l, _ := o.lookup()
	return l.note
}

// GivesVerdict 这一档能不能下"新旧"结论（false = 说不清，屏面必须灰字并明说）。
func (o UpdateOutcome) GivesVerdict() bool {
	l, _ := o.lookup()
	return l.verdict
}

// UpdateResult 是一次检查更新的落点（装配层异步查完也能直接 SetUpdate 塞进来）。
type UpdateResult struct {
	Outcome UpdateOutcome
	// Detail 是补充事实（版本号、远端地址、错误原文）；空 = 没有。
	Detail string
}

// SetUpdate 记一次检查更新的结果（从别的线程调用要走 app.Invalidator）。
func (p *SettingsPanel) SetUpdate(r *UpdateResult) { p.update = r }

// ---------------------------------------------------------------- 屏面

// SettingsPanel 是设置页的模型。
//
// 回调字段的约定统一：**nil = 那件能力不在，整件不画**（不画灰钮、不画占位）。
type SettingsPanel struct {
	systemManagementState
	storageSettings
	section string
	// Prefs 是屏面直接改的偏好（NewSettings 已读好；nil 时用默认值）。
	Prefs *ledger.Prefs
	// PrefsErr 是读偏好的失败说明（空 = 正常）。坏了不折成默认值（红线 A2），
	// 但屏面照样能用：改动会覆盖写成一枚新文件，那句原因一直摆在上面。
	PrefsErr string
	// Home 是数据根；空 = dataroot.Root()（口径只在 dataroot 一处）。
	Home string
	// Version 是归墟自己的版本号（装配层传；空 = 屏面明写"未登记"）。
	Version string

	// Copyright 是"关于"页的版权署名（装配层注入：判据 legacy-free-runtime
	// 不许运行时包写死旧家字样，署名属装配层的数据）。
	Copyright string

	// Repo 是项目主页 URL（装配层注入；空 = 不画）。
	Repo string
	// Autostart 是开机自启的回读结果（装配层从平台层取来）。
	Autostart AutostartView

	// OnOpenDataDir 打开数据目录（界面不认识 shell/注册表，必须注入）。
	// AI 接入分区状态：自身 exe 路径、portkill 授权回读、行尾话术。
	exePath    string
	aiPortkill bool
	aiServers  []mcpwizard.Server // 本机 MCP 服务台账（进分区扫一次，只读汇总）
	// aiClientServers 是"每家客户端接了哪些 MCP"的正向清单（按客户端 ID 缓存），
	// 与 aiServers 同一次扫描装配，逐帧只查表不读档。
	aiClientServers map[string][]mcpwizard.Server
	aiTab           string // AI 接入页签："客户端" / "技能库" / "工具与授权" / "台账与片段"
	aiSkillRoots    []mcpwizard.SkillRoot
	aiSwitches      []mcp.ToolSwitch
	aiLib           []libEntry // 内置技能库 × 客户端 的落地对账（进分区算一次）
	aiScanned       bool       // 进分区扫一次；逐帧读客户端大档是性能地雷
	aiPreviewKey    string     // 正在预览的技能（client/name 复合键；再点同一枚 = 收起）
	aiPreviewText   string
	aiClients       []mcpwizard.Status
	aiAccessErr     string
	aiNote          string

	OnOpenDataDir func(root string) error
	// 托盘菜单分区（tray_menu.go）：目录与选文件回调由装配层注入；
	// TrayNote 是最近一次结果话术（页面与托盘启动失败都写它）。
	TrayCatalog func() []TrayChoice
	OnPickExe   func() (string, error)
	TrayNote    string
	trayEntries []TrayEntry
	trayErr     string
	trayLoaded  bool // 进分区重读一次现场（配置可能被手改）
	trayPicking bool
	// OnCheckUpdate 查一次上游更新，返回六档之一 + 补充事实。
	OnCheckUpdate func() (UpdateOutcome, string)
	// OnSelfUpdate 执行一次「更新并重启」：装配层把 Plan→Download→Apply→Relaunch
	// 串成整链，report 供后台分段如实回显（大小与版本话术全部由后端算好，
	// 界面只搬运）。nil = 这件能力不在，钮不画。
	OnSelfUpdate func(report func(string)) error
	// OnOpenRepo 用系统浏览器打开仓库主页（装配层注入平台回调；nil = 只给复制）。
	OnOpenRepo func(url string) error
	// OnSetAutostart 开/关自启（写注册表在平台层，界面只投递意图）。
	OnSetAutostart func(enable bool) error
	// OnEnsureSelfLink 在桌面建/改指归墟自己的快捷方式，返回落位路径。
	// （桌面链是平台动作，界面不碰 shell —— 与自启同口径。）
	OnEnsureSelfLink func() (string, error)
	// OnPrefsChanged 在偏好改动**已落盘之后**回调（装配层据此换 PageConfig 的档位）。
	// 为 nil 只是不通知装配层，屏面自己照改照存。
	OnPrefsChanged func(*ledger.Prefs)

	// **绑定直接落在偏好字段上**（地址稳定，控件身份不会每帧换），
	// drawn* 记的是"上一帧画着的值"—— 用来认出机主这一帧点翻了哪一项。
	// 为什么不能拿"本帧开头的值"当旧值比：viva 的 Switch 在**派发指针事件时**
	// 就把值写掉了（不等下一帧），先读后比会把刚点出来的那一下抹平（实测）。
	drawnTheme          string
	drawnNotify         bool
	notifySeen          bool
	askKill             bool
	drawnAskKill        bool
	askKillSeen         bool
	savedFor, startNote string
	// selfLinkNote 是"创建桌面快捷方式"按钮的最近结果话术。
	selfLinkNote string

	// saved 是最近一次落盘的结果话术。
	saved string
	// note 是最近一次按钮动作的结果话术（开目录失败、自启投递结果…）。
	note string
	// repoNote 是仓库行（打开/复制）的最近结果话术。
	repoNote string
	// update 是最近一次检查更新的结果。
	update *UpdateResult
	// updateBusy/updateCh 是异步检查的现场：钮点下先画"正在检查"，
	// 网络在后台跑完经通道回流（界面线程不等网络，与重测体积同一手法）。
	updateBusy bool
	updateCh   chan UpdateResult
	// selfUpdate* 是「更新并重启」的状态机：钮只在接了线且检查结论为
	// 「有可用更新」时出现；点击后逐段回显装配层 report 的进展话术，
	// final 步把 busy 落下（成功路径由装配层直接退出进程，落不到这里）。
	selfUpdateBusy bool
	selfUpdateNote string
	selfUpdateCh   chan selfUpdateStep
}

// selfUpdateStep 是「更新并重启」通道上的一格：一段进展话术，或终局。
type selfUpdateStep struct {
	note  string
	final bool
}

// NewSettings 读偏好并造设置屏面。
//
// **读偏好失败不折成默认值**：屏面会明写原因（PrefsErr），
// 同时仍给一枚默认偏好好让界面可用 —— 两件事分开说，不互相顶掉。
func NewSettings(root string) *SettingsPanel {
	p := &SettingsPanel{Home: root}
	prefs, err := ledger.ReadPrefs(root)
	if err != nil {
		p.PrefsErr = err.Error()
		p.Prefs = ledger.DefaultPrefs()
	} else {
		p.Prefs = prefs
	}
	return p
}

// Root 返回屏面用的数据根（dataroot 的口径只在这里取一次）。
func (p *SettingsPanel) Root() string {
	if p.Home != "" {
		return p.Home
	}
	return dataroot.Root()
}

// Theme 是屏面现在的配色档位（装配层据此组 PageConfig 的主题）。
func (p *SettingsPanel) Theme() string {
	if p.Prefs == nil {
		return ledger.DefaultTheme
	}
	return ledger.NormalizeTheme(p.Prefs.Theme)
}

// Enter 是"刚从别的页切进设置页"的入口钩子（装配层页变时调一次）：
// 作废 AI 接入现场快照——机主可能刚在托管页点了接入，客户端配置已变，
// 旧台账继续上屏等于编事实（红线 A2）。分区钮内的重置只覆盖"页内切换"，
// 覆盖不了"停在 AI 接入页直接离开再回来"这条路径。
func (p *SettingsPanel) Enter() { p.aiScanned = false }

// Page 是设置页的屏面。
func (p *SettingsPanel) Page(c ui.C) {
	if p.Prefs == nil {
		p.Prefs = ledger.DefaultPrefs()
	}
	if p.section == "" {
		p.section = "常规偏好"
	}
	ui.Column(c.Key("settings")).Fill().Gap(space8).Children(func() {
		nav := c.Key("settings-navigation")
		ui.Flow(nav).FillWidth().Gap(space4).Children(func() {
			for _, name := range [...]string{"常规偏好", "托盘菜单", "外观主题", "存储目录", "AI 接入", "系统管理", "关于与更新"} {
				b := button(nav.Key(name), name, buttonToolbar)
				if p.section != name {
					b.Outline()
				}
				if b.Clicked() {
					if name == "AI 接入" {
						p.aiScanned = false // 进分区重新扫现场（客户端配置可能已被手改）
					}
					if name == "托盘菜单" {
						p.trayLoaded = false // 同理：guixu-tray.json 可能被手改
					}
					p.section = name
				}
			}
		})
		ui.Scroll(c.Key("settings-content").Key(p.section)).Fill().AlwaysScrollbars().ScrollbarLabels("滚动设置内容", "").Children(func() {
			ui.Column(c).FillWidth().Gap(space8).Children(func() {
				if p.PrefsErr != "" {
					// 偏好坏了要明写，不许悄悄按默认值演（红线 A2）。
					warning := c.Key("prefs-error")
					ui.Column(warning).FillWidth().Gap(space4).Pad(space8).Radius(radius8).Border(1, c.Theme().Danger).Children(func() {
						ui.Wrap(warning, "无法读取偏好设置："+p.PrefsErr).Color(c.Theme().Danger).Bold()
						ui.Wrap(warning, "当前显示默认设置。更改任一选项将覆盖原设置文件。").Muted()
					})
				}

				group := func(title string, body func(ui.C)) {
					g := c.Key(title)
					ui.Column(g).FillWidth().Pad(space12).Gap(space8).Radius(radius12).Background(c.Theme().Card).Border(1, c.Theme().Border).Shadow(ui.ShadowXS).Children(func() {
						ui.Text(g, title).FontSize(c.Theme().Metrics.ScaledText(font16)).Bold()
						body(g)
					})
				}
				switch p.section {
				case "AI 接入":
					group(p.section, p.aiAccessSection)
				case "系统管理":
					p.systemManagement(c)
				case "存储目录":
					group(p.section, p.storageManagement)
				case "外观主题":
					group(p.section, p.appearanceSettings)
				case "托盘菜单":
					group(p.section, p.trayMenuSection)
				case "常规偏好":
					// 设置总览并入本页（2026-12-11 机主裁定）：总览里的配色与外观主题重复、
					// 通知与本页重复，整页是冗余;合并后按主题拆三张卡,不再是一根长卡片。
					group("开机与退出", p.generalStartup)
					group("通知与日志", p.generalNotifyLog)
					group("强杀确认", p.killGuardSection)
				case "关于与更新":
					group(p.section, p.aboutSection)
				}
				ui.Wrap(c, BoundaryStatement).Muted()
			})
		})
	})
}

// themeSection 画配色三档（分段选择，选中态一眼可见）。
//
// 没有"保存"按钮：点了就落盘 —— 设置页留一枚保存钮反而会造出
// "改了没存"这种要机主自己记住的状态。
func (p *SettingsPanel) themeSection(c ui.C) {
	ui.Wrap(c, "配色 · 选择后立即生效").Muted()
	// 文件里可能是个我认不出的档位（人手改过）：先在**内存里**折回默认档，
	// 不因此写盘 —— 屏面必须有一段是选中态，而机主没点过任何东西。
	if p.Prefs.Theme != p.Theme() {
		p.Prefs.Theme = p.Theme()
	}
	if p.drawnTheme == "" {
		p.drawnTheme = p.Prefs.Theme // 第一帧只是认识现状，不算改动
	}
	tk := tokensFor(*c.Theme())
	ui.Row(c).Gap(space4).Pad(space4).Radius(radius8).Background(c.Theme().Muted).
		FocusGroup(ui.FocusHorizontal).Children(func() {
		for _, mode := range ledger.Themes {
			label := ledger.ThemeLabel(mode)
			tab := ui.TabBase(c.Key(mode), &p.Prefs.Theme, mode, label).
				Height(inputHeight).PadX(space12).Radius(radius6).Items(ui.Center).Justify(ui.Center)
			color, hover := tk.RowText, tk.RowHover
			if p.Prefs.Theme == mode {
				tab.Background(c.Theme().Primary)
				color, hover = c.Theme().PrimaryForeground, c.Theme().Primary
			}
			tab.Transition().
				Hover(ui.Look{}.Background(hover)).
				Pressed(ui.Look{}.Background(hover)).
				Focus(ui.Look{}.Ring(tk.Ring, tk.FocusRing)).
				Children(func() { ui.Text(c, label).FontSize(c.Theme().Metrics.ScaledText(font13)).Color(color) })
		}
	})
	if p.Prefs.Theme != p.drawnTheme {
		p.drawnTheme = p.Prefs.Theme
		p.record()
		p.savedFor = "theme"
	}
	ui.Text(c, "当前配色："+ledger.ThemeLabel(p.Theme())).Muted()
	if p.savedFor == "theme" {
		ui.Wrap(c, p.saved)
	}
}

// aboutSection 画版本号与检查更新（六档话术表驱动）。
func (p *SettingsPanel) aboutSection(c ui.C) {
	if p.OnSelfUpdate == nil {
		ui.Wrap(c, "检查更新仅访问发布源，不会下载或安装软件。").Muted()
	} else {
		ui.Wrap(c, "检查更新仅访问发布源；「更新并重启」只在按下后取件，逐字节校验官方摘要，不符不落位。").Muted()
	}
	if p.Version == "" {
		ui.Wrap(c, "版本：未知")
	} else {
		ui.Wrap(c, "版本 "+p.Version)
	}
	if p.Copyright != "" {
		ui.Wrap(c, p.Copyright).Muted()
	}
	if p.Repo != "" {
		// 仓库行：地址 + 打开（浏览器）+ 复制（剪贴板）。两个动作都走注入/平台，
		// 结果话术落在行尾灰字，失败不弹任何窗。
		ui.Row(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			ui.Text(c, "仓库："+p.Repo).Muted().Grow(1).Ellipsis()
			if p.OnOpenRepo != nil && button(c.Key("repo-open"), "打开", buttonInline).Outline().Clicked() {
				if err := p.OnOpenRepo(p.Repo); err != nil {
					p.repoNote = "无法打开仓库：" + err.Error()
				} else {
					p.repoNote = "已在系统浏览器打开"
				}
			}
			if button(c.Key("repo-copy"), "复制", buttonInline).Outline().Clicked() {
				if err := app.SetClipboardText(p.Repo); err != nil {
					p.repoNote = "复制失败：" + err.Error()
				} else {
					p.repoNote = "已复制仓库地址"
				}
			}
		})
		if p.repoNote != "" {
			ui.Wrap(c, p.repoNote).Muted()
		}
	}
	if p.OnCheckUpdate == nil {
		// 没接取数：明写为什么这里没有钮（纪律 3：能力可以裁，空白要自己说）。
		ui.Wrap(c, "更新检查不可用。").Muted()
		return
	}
	if button(c, "检查更新", buttonPrimary).Disabled(p.updateBusy).Clicked() {
		p.startUpdate()
	}
	select {
	case r := <-p.updateCh:
		p.update, p.updateBusy, p.updateCh = &r, false, nil
	default:
	}
	if p.updateBusy {
		ui.Wrap(c, "正在检查发布源…").Muted()
	}
	if p.update == nil {
		return
	}
	r := p.update
	if r.Outcome.GivesVerdict() {
		ui.Wrap(c, r.Outcome.Text()).Bold()
	} else {
		// 说不清的三档：灰着说"判不了"，绝不演成正常/最新。
		ui.Wrap(c, r.Outcome.Text()+"（无法判断是否有更新）").Muted()
	}
	ui.Wrap(c, r.Outcome.Note()).Muted()
	if r.Detail != "" {
		ui.Wrap(c, "详情："+r.Detail).Muted()
	}
	p.selfUpdateSection(c, r.Outcome)
}

// selfUpdateSection 画「更新并重启」钮与其分段回显。
//
// 出现条件两个都硬：接了线（OnSelfUpdate ≠ nil）且检查结论是「有可用更新」——
// 没查过、查出来是别的档，都不给按（红线 A3：能力可以裁，空白要自己说；
// 而"能不能更新"这件事只有检查结论知道）。分段话术全部由装配层算好递来，
// 这里只搬运（判据 ui-numeric-single-source）。
func (p *SettingsPanel) selfUpdateSection(c ui.C, outcome UpdateOutcome) {
	if p.OnSelfUpdate == nil || outcome != UpdateAvailable {
		return
	}
drain:
	for {
		select {
		case st := <-p.selfUpdateCh:
			p.selfUpdateNote = st.note
			if st.final {
				p.selfUpdateBusy, p.selfUpdateCh = false, nil
				break drain
			}
		default:
			break drain
		}
	}
	if button(c, "更新并重启", buttonPrimary).Disabled(p.selfUpdateBusy).Clicked() {
		p.startSelfUpdate()
	}
	if p.selfUpdateBusy && p.selfUpdateNote == "" {
		ui.Wrap(c, "正在准备更新…").Muted()
	} else if p.selfUpdateNote != "" {
		ui.Wrap(c, p.selfUpdateNote)
	}
}

// startSelfUpdate 把一次「更新并重启」投到后台（与检查更新同一通道手法）：
// report 从别的线程把分段进展塞进通道，回流靠 StorageInvalidate 刷帧；
// 重复点击由 selfUpdateBusy 挡下——下载中途再点一次等于同时开两条替换链。
func (p *SettingsPanel) startSelfUpdate() {
	if p.selfUpdateBusy || p.OnSelfUpdate == nil {
		return
	}
	ch := make(chan selfUpdateStep, 16)
	p.selfUpdateCh, p.selfUpdateBusy, p.selfUpdateNote = ch, true, ""
	run := p.OnSelfUpdate
	invalidate := p.StorageInvalidate
	go func() {
		report := func(text string) {
			select {
			case ch <- selfUpdateStep{note: text}:
			default: // 通道满 = 屏面已离场，进展话术丢弃不碍事实
			}
			if invalidate != nil {
				invalidate()
			}
		}
		err := run(report)
		note := "更新失败：" + err.Error() + "。当前版本继续可用。"
		if err == nil {
			// 成功路径装配层会直接重启退出；真回到这里 = 替换完成但没重启成。
			note = "新版已就位，未能自动重启：关闭窗口后重新打开即为新版。"
		}
		select {
		case ch <- selfUpdateStep{note: note, final: true}:
		default:
		}
		if invalidate != nil {
			invalidate()
		}
	}()
}

// startUpdate 把一次检查更新投到后台：网络在装配层回调里跑，界面线程不等它。
// 结果经通道回流，StorageInvalidate 刷帧（与存储重测同一手法）；
// 回调若从别的窗口生命周期来，重复点由 updateBusy 挡下。
func (p *SettingsPanel) startUpdate() {
	if p.updateBusy || p.OnCheckUpdate == nil {
		return
	}
	ch := make(chan UpdateResult, 1)
	p.updateCh, p.updateBusy = ch, true
	invalidate := p.StorageInvalidate
	check := p.OnCheckUpdate
	go func() {
		outcome, detail := check()
		ch <- UpdateResult{Outcome: outcome, Detail: detail}
		if invalidate != nil {
			invalidate()
		}
	}()
}

// autostartSection 画开机自启的**回读**三档（+ 可选的两颗钮）。
func (p *SettingsPanel) autostartSection(c ui.C) {
	ui.Wrap(c, "仅更改当前用户的归墟启动项，不影响其他程序。").Muted()
	ui.Wrap(c, "实际状态："+p.Autostart.Text())
	if p.Autostart.Tier == AutostartUnreadable && p.Autostart.Raw != "" {
		ui.Wrap(c, "注册表值："+p.Autostart.Raw).Muted()
	}
	if p.OnSetAutostart == nil {
		ui.Wrap(c, "当前无法更改启动项。").Muted()
		return
	}
	ui.Flow(c).FillWidth().Gap(space8).Children(func() {
		if p.Autostart.Tier != AutostartOn && button(c.Key("on"), "开启自启", buttonToolbar).Outline().Clicked() {
			p.applyAutostart(true)
		}
		if p.Autostart.Tier != AutostartOff && button(c.Key("off"), "关闭自启", buttonToolbar).Outline().Clicked() {
			p.applyAutostart(false)
		}
	})
	if p.startNote != "" {
		ui.Wrap(c, p.startNote)
	}
}

// applyAutostart 投递一次自启开关。
//
// 屏面**不装作已经生效**：写注册表的回读要等装配层下一次刷新 Autostart，
// 这里只说投递结果（红线：未确认不许折成成功）。
func (p *SettingsPanel) applyAutostart(enable bool) {
	verb := "开启"
	if !enable {
		verb = "关闭"
	}
	if err := p.OnSetAutostart(enable); err != nil {
		p.startNote = verb + "自启失败：" + err.Error()
		return
	}
	p.startNote = "已请求" + verb + "自启，请以实际状态为准。"
}

// applySelfLink 投递一次"桌面放归墟快捷方式"。
//
// 与自启同纪律：结果只说投递去向，路径给得出才算成，不演"已生效"。
func (p *SettingsPanel) applySelfLink() {
	path, err := p.OnEnsureSelfLink()
	if err != nil {
		p.selfLinkNote = "创建桌面快捷方式失败：" + err.Error()
		return
	}
	p.selfLinkNote = "已指向当前归墟：" + path
}

// notifySection 画通知开关（点了就写 Prefs 并落盘）。
func (p *SettingsPanel) notifySection(c ui.C) {
	if !p.notifySeen {
		p.notifySeen = true
		p.drawnNotify = p.Prefs.Notify // 第一帧只是认识现状，不算改动
	}
	ui.Switch(c, &p.Prefs.Notify, "任务结束时发送系统通知")
	if p.Prefs.Notify != p.drawnNotify {
		p.drawnNotify = p.Prefs.Notify
		p.record()
		p.savedFor = "notify"
	}
	if p.Prefs.Notify {
		ui.Text(c, "已开启系统通知").Muted()
	} else {
		ui.Text(c, "已关闭，仅在窗口中显示结果").Muted()
	}
	if p.savedFor == "notify" {
		ui.Wrap(c, p.saved)
	}
}

// killGuardSection 画「强杀前确认」开关（端口查杀路径消费）。
//
// 偏好存的是 ledger.Prefs.AskBeforeKill「不再询问」名单（键为 spec 的 ID）：
// 默认空名单 = 每次都问 —— 这是安全的一侧；关掉只把 FeaturePortKill 记入名单，
// 托管软件等其他家的确认闸不受影响（闸仍在各自流程里，本批只接了端口查杀）。
func (p *SettingsPanel) killGuardSection(c ui.C) {
	if !p.askKillSeen {
		p.askKillSeen = true
		p.askKill, p.drawnAskKill = p.Prefs.AsksBeforeKill(spec.FeaturePortKill), p.Prefs.AsksBeforeKill(spec.FeaturePortKill)
	}
	ui.Switch(c.Key("kill-confirm"), &p.askKill, "结束端口占用进程前先确认")
	if p.askKill != p.drawnAskKill {
		p.drawnAskKill = p.askKill
		p.Prefs.SetAskBeforeKill(spec.FeaturePortKill, p.askKill)
		p.record()
		p.savedFor = "killguard"
	}
	if p.askKill {
		ui.Wrap(c, "端口查杀页点击「结束进程…」会先弹二次确认，确认后才终止。").Muted()
	} else {
		ui.Wrap(c, "已勾不再询问：端口查杀页点击「结束进程…」将直接终止，结果照实报告；其他强杀流程仍按各自确认闸执行。").Muted()
	}
	if p.savedFor == "killguard" {
		ui.Wrap(c, p.saved)
	}
}
