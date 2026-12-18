// Package ui 是归墟的屏面层：viva 组件的声明。
//
// 层次约定（见 docs/地基形状.md §3）：
//
//	ui  → {engine, spec, ledger} → platform
//
// **本包只管"怎么显示"，不管"怎么做事"** —— 显示什么由 spec 与归墟自己的账给。
//
// # 界面只读归墟自己的账（硬口径）
//
// 现读外部工具的账是**定时炸弹**：依赖对象哪天不在，主窗口开出来就是"无账"。
// 这里的数据源只有一个 —— `<root>/state/guixu.json`（归墟自己写的账）+ spec 目录。
// 判据 `legacy-free-runtime` 扫本包，出现指向外部工具箱的路径或标识即红。
package ui

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

// Model 是主界面的模型。
type Model struct {
	// OnCheckUpdates checks the snapshot without installing; report runs once per ID on the UI thread.
	// kind 是封闭词表（available/none/fail/other）：屏面按它汇总分档上色，不解析话术。
	OnCheckUpdates func(targets map[string]string, report func(id, message, kind string))
	// OnUpgradeHosted 是"一键升级"的批量位：dryRun=true 只出预览计划（一个字节不写），
	// false 才真装（每家仍走完整装链，装配层不降校验）。report 每家完成调一次、
	// done 整批收尾调一次；逐条是带调性的 BatchLine（调性由装配层从引擎状态映射，
	// 屏面只按档取色、不自己算数），运行在 UI 线程。
	OnUpgradeHosted func(targets map[string]string, dryRun bool, report func(BatchLine), done func(summary string))
	// OnPruneHosted 是"清理旧版"的批量位：以生效版为保留锚，dryRun=true 只预览占用明细。
	// 回调约定与 OnUpgradeHosted 相同（后端逐条报 + 汇总，UI 不认识引擎类型）。
	OnPruneHosted                                         func(ids []string, dryRun bool, report func(BatchLine), done func(summary string))
	upgradeFlow                                           batchFlow
	pruneFlow                                             batchFlow
	batchPanel                                            string // "" / "upgrade" / "prune"：批量面板一次只看一条流
	updateChecks                                          map[string]workbenchCheck
	updatePending                                         int
	workbenchQuery                                        string
	workbenchFilter                                       string
	moduleCatalogSelected                                 bool
	focusWorkbenchSearch                                  bool
	recentApplicationIDs                                  []string
	externalPages                                         []NavItem
	presence                                              map[string]string
	presenceRecheck                                       func(id string)
	running                                               map[string][]InstanceStatus
	versionsPanel, processPanel, importEntry, importPanel func(ui.C, string)
	shortcutPanel                                         func(ui.C, string) string
	consoleExtras                                         map[string]func(ui.C)
	archives                                              map[string]*archivePanel
	hostedTab                                             string // 空值为控制台，否则为版本管理/数据目录。
	// 托管页「数据目录」页签：装配层注入解析器与打开回调，界面只搬运、不自己算路径。
	hostedDataDirs     func(id string) []HostedDataDir
	hostedDataDescribe func(id, rel string) string
	OnOpenHostedDir    func(path string) error
	hostedDataExpanded map[string]bool
	hostedDataSizes    map[string]hostedDirStat
	hostedDataSizesAt  time.Time
	hostedDataNote     string
	aboutOpen          bool
	// rows 是表格的数据源。
	//
	// 用 ui.TableRows（= [][]string 的具名类型）而不是 [][]string：
	// 它自带 Len/Cell 两个方法，正好实现 ui.TableSource。
	rows ui.TableRows
	// rowIDs 与 rows 一一对应：表格首列显示 spec 里的中文名（给人看），
	// 但详情要按 ID 找账目条目（给机器用）。两列不能混。
	// 排序时必须一起重排，否则点了一行会显示另一家的详情。
	rowIDs []string
	// table 是表格的交互状态。
	table ui.TableState
	// Counts for the workbench summary, refreshed with the ledger.
	hostedCount, activeCount int
	// own 是归墟自己的账；nil 表示读失败（此时 err 非空）。
	own *ledger.OwnLedger
	// drift 是"账与现场对不上"的逐条说明（以现场为准算出来的）。
	drift []string
	// err 是读账失败的说明（红线 A2：失败要说清，不许假装没事）。
	err string
	// actionRunner 由 cmd 层注入：**UI 不 import engine**（依赖方向判据）。
	// 签名只暴露"动词 + 结果文字"，UI 不认识命令号、窗口类名、PID。
	actionRunner func(softwareID, verb string) (ok bool, text string)
	// actionResult 是最近一次动作的结果，画在详情下方。
	actionResult string
	// aboutNote 是关于区仓库地址「复制/打开」的反馈，只在关于区显示。
	aboutNote string

	// The loader starts work off-thread and delivers the result on the UI thread.
	remoteLoader   func(string, func(RemoteVersions))
	remote         map[string]*remoteVersionsState
	versionActions VersionActions
	versionBusy    bool
}

// SetActionRunner 注入动作执行回调。
//
// nil = 没有执行器（例如离线判据）⇒ 界面不画按钮，
// 不是画一颗点了没反应的假钮（红线 A3）。
func (m *Model) SetActionRunner(fn func(softwareID, verb string) (ok bool, text string)) {
	m.actionRunner = fn
}

// RemoteVersions is the result from the assembly layer; all text is display-ready.
type RemoteVersions struct {
	Rows      []VersionRow
	Source    string
	FetchErr  string
	Notice    string
	FetchedAt string
	FromCache bool
}

type remoteVersionsState struct {
	RemoteVersions
	loading        bool
	confirmVersion string
	operationText  string
	transfer       *DownloadProgress
}

// SetRemoteLoader injects a non-blocking request whose completion runs on the UI thread.
// A nil loader hides the remote versions section.
func (m *Model) SetRemoteLoader(fn func(string, func(RemoteVersions))) {
	m.remoteLoader = fn
}

// SelectedID 返回清单当前选中的 id（空 = 没选）。
func (m *Model) SelectedID() string {
	i := m.table.Selected()
	if i < 0 || i >= len(m.rowIDs) {
		return ""
	}
	return m.rowIDs[i]
}

// remoteVersions starts a request only on first access or explicit retry.
func (m *Model) remoteVersions(id string, refresh bool) *remoteVersionsState {
	state := m.remote[id]
	if state == nil {
		state = &remoteVersionsState{}
		if m.remote == nil {
			m.remote = make(map[string]*remoteVersionsState)
		}
		m.remote[id] = state
	} else if state.loading || !refresh {
		return state
	}
	state.loading = true
	state.FetchErr = ""
	m.remoteLoader(id, func(r RemoteVersions) {
		if r.FetchErr != "" && state.FetchedAt != "" {
			state.FetchErr = r.FetchErr
			state.FromCache = true
			for i := range state.Rows {
				if state.Rows[i].BlockedNote == "" {
					state.Rows[i].BlockedNote = "旧缓存仅供查看，请在官方源恢复后刷新。"
				}
			}
		} else {
			state.RemoteVersions = r
		}
		state.loading = false
	})
	return state
}

// Select 按 id 选中清单里的那一行（侧栏点进来时用）。
//
// 为什么需要它：表格里存的是**下标**，而侧栏给的是 **id**。
// 两边不接起来，从侧栏点进托管页就是一片空白 —— 屏面看着像"这页没做"，
// 其实是选中态没传过来（实测踩过）。
func (m *Model) Select(id string) bool {
	for i, x := range m.rowIDs {
		if x == id {
			if m.SelectedID() != id {
				m.hostedTab, m.actionResult, m.aboutNote = "", "", ""
				m.aboutOpen = false
			}
			m.table.Select(i)
			return true
		}
	}
	return false
}

// Hosted 是"托管页"的内容：选中那一家的详情（含远端版本表）。
//
// 页头和操作固定；剩余空间给版本表或本地凭据，二者各自滚动。
func (m *Model) Hosted(c ui.C) {
	if m.err != "" {
		ui.Text(c, "无法读取安装记录："+m.err).FontSize(font13).Color(c.Theme().Danger)
		return
	}
	ui.Column(c.Key("hosted:" + m.SelectedID())).Fill().Gap(space8).Children(func() {
		if id := m.SelectedID(); id != "" {
			m.hostedControls(c, id)
		}
	})
}

// NewModel 读归墟自己的账并备好表格数据。
//
// **读账失败不许折成空表**（红线 A2）：失败时表里是空，但界面明写失败原因。
func NewModel() *Model {
	// 默认落模块目录：打开归墟先看"能用什么"，软件管理是操作面。
	m := &Model{moduleCatalogSelected: true}
	m.reloadLedger()
	return m
}

func (m *Model) reloadLedger() {
	selected := m.SelectedID()
	root := dataroot.Root()
	led, err := ledger.ReadOwnLedger(root)
	if err != nil {
		m.err = err.Error()
		return
	}
	m.err = ""
	m.own = led
	m.drift, err = ledger.DriftOwn(root)
	if err != nil {
		m.err = err.Error()
		return
	}
	m.buildRows()
	m.Select(selected)
}

// buildRows 把"登记的家 + 自己的账"合成表格行。
//
// 行来自 **spec 目录**（登记过才是归墟要管的一家），落位信息从自己的账来。
// 只登记没装过的也列出来（状态"未托管"）—— 那是待办，不该被藏掉；
// 但**账里有落位却没登记 spec 的，也要列出来并标警告**（那是判据会红的现场）。
func (m *Model) buildRows() {
	if m.own == nil {
		return
	}
	type rowPair struct {
		row []string
		id  string
	}
	pairs := []rowPair{}
	seen := map[string]bool{}

	for _, s := range spec.All() {
		seen[s.ID] = true
		if s.Hidden {
			continue // 账里有它的落位，但不上软件管理表（内置副本走专属页）
		}
		e := m.own.Entries[s.ID]
		pairs = append(pairs, rowPair{id: s.ID, row: []string{
			s.NameCN, statusOf(e), activeOf(e), hostedOf(e), flagsOf(s.ID, e, m.drift),
		}})
	}
	// 账里有、spec 没登记：界面必须说出来，否则落位成了没人认领的孤儿目录
	for id, e := range m.own.Entries {
		if seen[id] {
			continue
		}
		pairs = append(pairs, rowPair{id: id, row: []string{
			id + "（未登记的软件）", statusOf(e), activeOf(e), hostedOf(e), "缺少软件信息",
		}})
	}

	sort.Slice(pairs, func(i, j int) bool {
		// 已托管的排前面：机主开界面多半是来看"我管着哪些"的，不是来看清单长度的
		if rankOf(pairs[i].row[1]) != rankOf(pairs[j].row[1]) {
			return rankOf(pairs[i].row[1]) < rankOf(pairs[j].row[1])
		}
		return pairs[i].row[0] < pairs[j].row[0]
	})
	rows := ui.TableRows{}
	ids := make([]string, 0, len(pairs))
	for _, p := range pairs {
		rows = append(rows, p.row)
		ids = append(ids, p.id)
	}
	m.rows = rows
	m.rowIDs = ids

	hosted, active := 0, 0
	for _, e := range m.own.Entries {
		if len(e.Versions) > 0 {
			hosted++
		}
		if e.ActiveVersion != "" {
			active++
		}
	}
	m.hostedCount, m.activeCount = hosted, active
}

// rankOf 给排序用的状态权重（已托管在前，未托管在后）。
func rankOf(status string) int {
	switch status {
	case "已托管":
		return 0
	case "未设生效版本":
		return 1
	default:
		return 2
	}
}

func statusOf(e *ledger.OwnEntry) string {
	switch {
	case e == nil || len(e.Versions) == 0:
		return "未托管"
	case e.ActiveVersion == "":
		return "未设生效版本"
	default:
		return "已托管"
	}
}

// statusTone 把状态词映射到 chip 色调：已托管走绿档，其余中性（旧实现chip-positive/neutral 口径）。
func statusTone(label string) badgeTone {
	if label == "已托管" {
		return badgeAccent
	}
	return badgeNeutral
}

func activeOf(e *ledger.OwnEntry) string {
	if e == nil || e.ActiveVersion == "" {
		return "—"
	}
	return e.ActiveVersion
}

func hostedOf(e *ledger.OwnEntry) string {
	if e == nil || len(e.Versions) == 0 {
		return "—"
	}
	return strings.Join(e.Versions, ", ")
}

// flagsOf 把"这一家哪里不对"压成一列短标记。
func flagsOf(id string, e *ledger.OwnEntry, drift []string) string {
	var out []string
	if e == nil || len(e.Versions) == 0 {
		out = append(out, "尚未安装")
	} else if e.ActiveVersion == "" {
		out = append(out, "待选择生效版本")
	}
	for _, d := range drift {
		if strings.HasPrefix(d, id+" ") || strings.HasPrefix(d, id+"：") {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		return "—"
	}
	return strings.Join(out, " ")
}

// quirksText 把 spec 的怪癖位拼成给机主看的一句话。
//
// 这里只做"把数据翻成人话"，**不认识任何具体软件** —— 换一家照样能用。
func quirksText(s spec.Spec) string {
	var out []string
	q := s.Quirks
	if q.Elevate {
		out = append(out, "需管理员运行")
	}
	if q.SelfUpdateConflicts {
		out = append(out, "自更新可能覆盖托管版本")
	}
	if q.ExternalInstances {
		out = append(out, "外部实例可接管")
	}
	if q.SingleInstanceGlobal {
		out = append(out, "全局单实例")
	}
	if q.DataRelocate {
		out = append(out, "重定向数据目录")
	}
	if q.MSIX {
		out = append(out, "MSIX 包")
	}
	if q.MD5OnlyDigest {
		out = append(out, "官方摘要只发 MD5，按弱一档校验")
	}
	return strings.Join(out, "、")
}

func (m *Model) receipts(c ui.C, id string, e *ledger.OwnEntry) {
	if e == nil || len(e.Versions) == 0 {
		ui.Text(c, "尚未安装。安装命令：guixu install "+id).Muted()
	} else {
		ui.Text(c, "本地安装版本").Muted()
		for _, v := range e.Versions {
			dir := dataroot.VersionDirIn(dataroot.Root(), id, v)
			mark := ""
			if e.ActiveVersion == v {
				mark = "  ← 生效"
			}
			ui.Text(c, "  "+v+"  "+dir+mark).Muted()
			if _, ok := e.Takeovers[v]; ok {
				ui.Text(c, "     "+receiptText(v, e)).Muted()
			}
		}
	}
	m.receiptNotes(c, id, e)
}

func (m *Model) receiptNotes(c ui.C, id string, e *ledger.OwnEntry) {
	for _, n := range e.NoteList() {
		ui.Text(c, "注："+n).Muted()
	}
	drift := m.driftFor(id)
	for _, d := range drift {
		ui.Text(c, "安装异常："+d).FontSize(font13)
	}
	if len(drift) == 0 {
		ui.Text(c, "安装记录与本地文件一致。").Muted()
	}
}

// receiptText 把一条落位凭据翻成一行可读的溯源信息。
//
// 摘要只打短写（前 12 位）：界面上没人核对 64 个字符，
// 但"有没有留摘要"必须一眼看得出 —— 空着就明写"缺摘要"（红线 A2）。
func receiptText(version string, e *ledger.OwnEntry) string {
	rec := e.Takeovers[version]
	kind := e.KindOf(version)
	switch kind {
	case ledger.KindFetch:
		return fmt.Sprintf("上游安装包 · %s · %s · 官方摘要 %s · %d 个文件 / %s",
			shortTag(rec.Tag), rec.Asset, shortHash(rec.ZipSHA256), rec.Files, humanBytes(rec.Bytes))
	case ledger.KindAdopt:
		return fmt.Sprintf("迁移安装 · 来源 %s · %d 个文件 / %s",
			filepath.Base(filepath.Dir(rec.FromDir)), rec.Files, humanBytes(rec.Bytes))
	default:
		return fmt.Sprintf("来源未知（%q），安装记录不完整", kind)
	}
}

func shortTag(t string) string {
	if t == "" {
		return "无标签"
	}
	return t
}

func shortHash(h string) string {
	if len(h) < 12 {
		return "缺摘要"
	}
	return h[:12] + "…"
}

func humanBytes(n int64) string { return ledger.SizeText(n) }

// driftFor 挑出属于这一家的漂移。
func (m *Model) driftFor(id string) []string {
	var out []string
	for _, d := range m.drift {
		if strings.HasPrefix(d, id+" ") || strings.HasPrefix(d, id+"：") {
			out = append(out, d)
		}
	}
	return out
}
