package ui

import (
	"fmt"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"guixu/internal/spec"
)

// 远端版本表：把 `guixu versions <id>` 那张表搬上屏（对齐清单 P0-1 / P0-2）。
//
// # 数据只有一个来源
//
// 行来自引擎的远端版本面（`engine.RemoteRow`）：上游每条发布一行，出局的原因写在
// 字段里，**不是静默少一条**。本包受依赖方向判据约束（`internal/ui` 不许 import
// `internal/engine`），所以这里放一份**字段逐一对应的行结构**，装配层一行转换即可
// （Go 允许底层结构相同的结构体互换）：
//
//	for _, r := range list.Rows {
//		vt.Rows = append(vt.Rows, ui.VersionRow(r))
//	}
//
// # 列序即优先级
//
// 窄屏**整列折叠**，折叠档由 `versionColumns` 这张唯一列宽表累加算出来
// （别处不再出现第二份宽度数字，也没有"到 700 就藏架构"式的魔法数）。
// 被折掉的列信息不丢：逐行的值进无障碍描述（`gfx.HitOptions.Description`）与
// 悬浮说明（viva 的无障碍名/描述就在 hit 上，本组件两条都填了，不需要退化路径）。
// 版本列与操作列钉住不折 —— 前者认行、后者让行还能动；没有它俩这张表就是张死表。
//
// # 不许演
//
// 状态四档圆点 + 状态词 + 「· 拒因/失败原因」同列上屏；下载百分比**封顶 99，
// 完成才 100**（完成 = 这一版已在归墟落位）；回调为 nil 就整件不画那颗钮
// （红线 A3：宁可不画，不画点了不会成事的死钮）；空表分「正在取版本…」/
// 「上游没有任何版本记录（附仓库地址）」/「远端不可达」三档，后两档永不互混，
// 也永不说"已是最新"。

// VersionRow 是版本表的一行，字段与 `engine.RemoteRow` 逐一对应（同名、同型、同序、无 tag）。
type VersionRow struct {
	// Version 是归一后的版本号（剥前导 v）—— 回调传的是它。
	Version string
	// Tag 是上游原样标签 —— 照显，不剥 v。
	Tag string
	// Pre 是上游给的预发布标记（不由界面解析后缀）。
	Pre bool
	// SizeBytes / SizeText 是上游包大小（人话档已在后端格式化，界面不再拼）。
	SizeBytes int64
	SizeText  string
	// Published 是发布日期（ISO 前 10 位，不换算时区、不做相对时间）。
	Published string
	// DigestHex 是官方摘要（剥掉算法前缀）；空 = 上游没给。
	DigestHex string
	// DigestText 是可信度档（官方摘要 / 无摘要）。
	DigestText string
	// Asset 是选中的资产名。
	Asset            string
	Packages         []spec.PackageChoice
	InstalledPackage string
	// ArchText / FormText 是架构与包形态档。
	ArchText string
	FormText string
	// ReleaseURL 是这一版的 Release 页（非空才出外链钮）。
	ReleaseURL string
	// Installed / Active / Running 是这一版在归墟这边的状态（以现场为准）。
	Installed bool
	Active    bool
	Running   bool
	// BlockedNote 是"为什么不能装"；空串 = 可装。
	BlockedNote string

	// 以下三档由后端算好（`engine.RemoteRow` 同名同型），界面一律不换算、不推断。
	// 共同纪律：**空串 = 这一档没有事实可说 ⇒ 整件不实例化**，
	// 不许画一个空位，更不许把"没落位/读不到/没数完"合并成同一个说法。

	// UptimeText 是这一版正在跑时的运行时长档（如"4 小时 58 分"）。
	// 空 = 没在跑，**或启动时刻读不到**（后者由后端留空，界面不许显示"0 分钟"）。
	UptimeText string
	// InstallSizeText 是这一版在归墟自己落位里的体量（如"约 3.0 KiB · 2 个文件"、"未统计完"）。
	// 空 = 这一版没落位（"没装"与"没数完"是两档，不许互混）。
	InstallSizeText string
	// DataDirText 是这一家的数据目录档（"存在 · 约 2.0 MiB · 1 个文件" / "未知"）。
	// 全表同值；"未知"不许显示成"没有数据"。
	DataDirText string
}

// Installable 报告这一版能不能直接装。
func (r VersionRow) Installable() bool { return r.BlockedNote == "" }

// VersionAction 是行级动作的一档：动词（回给装配层解释）+ 屏上标签。
//
// 名单由装配层从数据声明注入 —— **界面不维护任何一家、任何一个动词的名单**。
type VersionAction struct {
	Verb  string
	Label string
}

// VersionTable 是远端版本表组件。零值表示还没有取过版本。
type VersionTable struct {
	// Rows 是行，显示顺序就是这里的顺序（引擎已按版本降序排好）。
	Rows []VersionRow

	// Loading 是本次取数正在进行。Rows 可保留上一份快照供查看。
	Loading bool

	// Source 是上游仓库地址（空表与不可达都要让人自己去核）。
	Source string
	// FetchErr 是取数失败的原因；非空 = 远端不可达（**失败 ≠ 没有版本**）。
	FetchErr string
	// FromCache 表示清单来自旧缓存（上游此刻连不上）。
	FromCache bool
	Notice    string
	// FetchedAt 是最近一次取到清单的时间；空 = 还没有取到过。
	FetchedAt string

	// Progress 是版本 → 下载百分比（下载中才有；屏显封顶 99，完成才 100）。
	Progress map[string]int
	// Failed 是版本 → 失败原因（红档的输入；不给就画不出红档，可选）。
	Failed map[string]string

	// RowActions 是每行额外的动作钮；空 = 一颗都不画。
	RowActions []VersionAction

	// 回调：nil = 对应那颗钮整件不实例化。
	OnInstall       func(version string)
	OnPackage       func(version string, variant spec.PackageVariant, replace bool)
	OnUninstall     func(version string)
	OnCancelInstall func(version string)
	OnOpenURL       func(url string)
	OnRowAction     func(verb, version string)
}

// ---- 列（宽度与优先级的唯一来源）----

// colKey 认列：单元怎么画按它分支，列的其它属性都在这张表里。
type colKey uint8

const (
	colVersion colKey = iota
	colState
	colSize
	colPublished
	colAsset
	colArch
	colForm
	colTrust
	colAction
)

// versionColumn 是一列的声明：标题、宽度、是否钉住、纯文字档。
type versionColumn struct {
	key    colKey
	title  string
	width  float32
	pinned bool
	text   func(t *VersionTable, r VersionRow) string
}

// versionColumns 是**列序与列宽的唯一来源**：表头、单元、折叠档、无障碍名
// 全从这里读，改这张表就等于改了整张屏。
//
// 宽度按"这列最常说多少字"给（例如大小列吃 "999.99 MiB"，发布列吃 ISO 日期），
// 顺序就是优先级：越靠前越晚被折叠。
var versionColumns = []versionColumn{
	{key: colVersion, title: "版本", width: 160, pinned: true,
		text: func(_ *VersionTable, r VersionRow) string {
			name := versionLabel(r)
			r.eachBadge(func(label string, _ badgeTone) { name += " · " + label })
			return name
		}},
	{key: colState, title: "状态", width: 170,
		text: func(t *VersionTable, r VersionRow) string {
			return strings.Join(nonEmpty(t.stateText(r), t.percentText(r), t.noteText(r)), " ")
		}},
	{key: colSize, title: "大小", width: 82,
		text: func(_ *VersionTable, r VersionRow) string { return dashIfEmpty(r.SizeText) }},
	{key: colPublished, title: "发布时间", width: 100,
		text: func(_ *VersionTable, r VersionRow) string { return dashIfEmpty(r.Published) }},
	{key: colAsset, title: "上游发布", width: 180,
		text: func(_ *VersionTable, r VersionRow) string { return dashIfEmpty(r.Asset) }},
	{key: colArch, title: "架构", width: 84,
		text: func(_ *VersionTable, r VersionRow) string { return dashIfEmpty(r.ArchText) }},
	{key: colForm, title: "形态", width: 72,
		text: func(_ *VersionTable, r VersionRow) string { return dashIfEmpty(r.FormText) }},
	{key: colTrust, title: "可信度", width: 76,
		text: func(_ *VersionTable, r VersionRow) string { return dashIfEmpty(r.DigestText) }},
	{key: colAction, title: "操作", width: 148, pinned: true,
		text: func(t *VersionTable, r VersionRow) string {
			return strings.Join(nonEmpty(t.actionNames(r)...), " ")
		}},
}

// fitColumns 按可用宽度挑出可见列：列序即优先级，从前往后累加宽度，
// 第一个放不下的列起整列折叠；钉住的列任何档都在。
//
// 宽度与列间距来自 versionColumns 与设计 token；fits 读取当前容器实际余量。
func fitColumns(fits func(float32) bool, gap float32) (visible, folded []versionColumn) {
	used := pinnedWidth(gap)
	visible = make([]versionColumn, 0, len(versionColumns))
	full := false
	for _, col := range versionColumns {
		if !col.pinned {
			if full || !fits(used+col.width+gap) {
				full = true
				folded = append(folded, col)
				continue
			}
			used += col.width + gap
		}
		visible = append(visible, col)
	}
	return visible, folded
}

// pinnedWidth 是钉住列（版本、操作）至少要占掉的宽度。
func pinnedWidth(gap float32) float32 {
	var w float32
	n := 0
	for _, col := range versionColumns {
		if col.pinned {
			w += col.width
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return w + gap*float32(n-1)
}

// ---- 屏面 ----

// View 画标题、取数状态和版本。取数期间已有的行照常保留。
func (t *VersionTable) View(c ui.C) {
	ui.Scroll(c.Key("version-rows")).Fill().AlwaysScrollbars().ScrollbarLabels("滚动远程版本", "").Children(func() {
		t.content(c, nil)
	})
}

// Content 是不自带滚动区的版本表面：独立管理页在页面外壳的滚动区里画它
// （View 给托管控制台——那边有自己的滚动容器）。headerAction 可 nil。
func (t *VersionTable) Content(c ui.C, headerAction func()) { t.content(c, headerAction) }

// content uses the enclosing page's scroll viewport, including for tall local sections.
func (t *VersionTable) content(c ui.C, headerAction func()) {
	th := c.Theme()
	gap, pad := float32(space8), float32(space8)
	rows := t.Rows

	ui.Container(c).FillWidth().Gap(gap).Children(func() {
		ui.Row(c).FillWidth().Gap(gap).Items(ui.Center).Children(func() {
			ui.Text(c, "远程可用版本").Grow(1).FontSize(th.Metrics.ScaledText(font16)).Bold()
			if headerAction != nil {
				headerAction()
			}
		})
		if s := t.captionText(); s != "" {
			ui.Wrap(c, s).Muted()
		}

		switch {
		case t.Loading && len(rows) > 0:
			ui.Text(c, loadingVersions).Muted()
		case !t.Loading && t.FetchErr != "":
			// 不可达要说清原因，并且**不许演成"上游没有版本"**（纪律 5）。
			ui.Wrap(c, "远端不可达："+t.FetchErr).Color(th.Danger)
			if t.Source != "" {
				ui.Wrap(c, "仓库："+t.Source).Muted()
			}
		}

		if len(rows) == 0 {
			ui.Row(c).FillWidth().Pad(space12).Radius(radius8).Background(th.Card).Children(func() {
				ui.Wrap(c, t.emptyText()).Color(emptyColor(th, t)).Grow(1)
			})
			return
		}

		// c.Bounds 是整个窗；按表所在的容器折叠才不会把侧栏宽度也算给版本表。
		visible, folded := fitColumns(func(width float32) bool {
			return c.AtLeast(ui.Width(width + 2*pad))
		}, gap)

		// 表头：只画可见列（缺席一律条件实例化，不占位）。
		ui.Row(c).FillWidth().Gap(gap).PadX(pad).PadY(space8).Radius(radius8).Background(th.Muted).Items(ui.Center).Children(func() {
			for _, col := range visible {
				id := ui.ID(c)
				ui.Text(c, col.title).Bold().FontSize(th.Metrics.FontSizeS).Width(col.width).Shrink(1).
					HitWith(id, col.title, gfx.HitOptions{Role: gfx.RoleColumnHeader, SkipFocus: true})
			}
		})

		for i, r := range rows {
			if i > 0 {
				ui.Divider(c)
			}
			t.row(c, i, r, visible, folded, gap, pad)
		}
		if len(folded) > 0 {
			// 折叠了哪些列要明说，否则机主以为上游本来就没有这些数据。
			ui.Wrap(c, foldedTitles(folded)+"（加宽窗口或悬停查看）").
				Muted().FontSize(th.Metrics.FontSizeS)
		}
	})
}

// row 画一行：可见列 + 整行的无障碍名/描述（折叠列的值在这儿回到屏外读者手里）。
func (t *VersionTable) row(c ui.C, i int, r VersionRow, visible, folded []versionColumn, gap, pad float32) {
	id := ui.ID(c)
	description := foldedValues(t, folded, r)
	hint := t.noteText(r)
	if hint == "" {
		hint = description
	} else if description != "" {
		hint += " · " + description
	}
	row := ui.Row(c.KeyInt(i)).FillWidth().Gap(gap).PadX(pad).PadY(space4).Items(ui.Center).MinHeight(rowHeight).
		HitWith(id, t.rowName(r, visible), gfx.HitOptions{
			Role:        gfx.RoleGroup,
			Description: description,
			SkipFocus:   true,
		})
	if hint != "" {
		row.Tooltip(hint)
	}
	row.Children(func() {
		for _, col := range visible {
			t.cell(c, col, r)
		}
	})
}

// eachBadge 让屏面和读屏使用同一组标签；当前选择不代表进程正在运行。
func (r VersionRow) eachBadge(show func(string, badgeTone)) {
	if r.Active {
		show("当前选择", badgeAccent)
	}
	if r.InstalledPackage != "" {
		show(r.InstalledPackage, badgeNeutral)
	}
	if r.Running {
		show("运行中", badgeNeutral)
	}
	if r.Pre {
		show("预发布", badgeWarning)
	}
}

// cell 画一个单元：版本、状态、操作有富内容，其余列是纯文字。
func (t *VersionTable) cell(c ui.C, col versionColumn, r VersionRow) {
	th := c.Theme()
	switch col.key {
	case colVersion:
		ui.Flow(c).Width(col.width).Shrink(1).Gap(space4).Items(ui.Center).Children(func() {
			badge(c, versionLabel(r), badgeNeutral).Bold().Ellipsis().Shrink(1)
			r.eachBadge(func(label string, tone badgeTone) {
				badge(c, label, tone).Shrink(0)
			})
		})
	case colState:
		pct, shown := t.percentOf(r)
		ui.Column(c).Width(col.width).Gap(space4).PadY(space4).Children(func() {
			ui.Row(c).Gap(space4).Items(ui.Center).Children(func() {
				ui.Row(c).Size(space8, space8).Radius(radiusPill).Shrink(0).Background(t.dotColor(th, r))
				word := ui.Text(c, t.stateText(r)).Ellipsis()
				switch t.tierOf(r) {
				case dotFailed:
					word.Color(th.Danger)
				case dotBlocked:
					word.Color(th.WarningColor())
				}
				if shown {
					ui.Text(c, fmt.Sprintf("%d%%", pct)).Muted()
				}
				if note := t.noteText(r); note != "" {
					// 拒因/失败原因必须上屏（不许静默少一行）；放不下就省略号 + 悬浮全文。
					ui.Text(c, note).Muted().Ellipsis()
				}
			})
			if shown {
				// 下载中的行内进度轨：贴在这行文字下面（封顶 99，所以它不会提前满格）。
				ui.Progress(c, float32(pct)/100).Width(col.width)
			}
			if facts := t.factText(r); facts != "" {
				// 第二行只说"这版在归墟家里的实况"：跑了多久、占多大。
				// 两档都空就整行不实例化（不留空位，也不写"未知"糊过去）。
				ui.Text(c, facts).Muted().Ellipsis()
			}
		})
	case colForm:
		ui.Row(c).Width(col.width).Items(ui.Center).Children(func() {
			if r.FormText == "" {
				ui.Text(c, col.text(t, r)).Muted()
			} else {
				badge(c, r.FormText, badgeNeutral).Ellipsis()
			}
		})
	case colAction:
		t.actions(c, r, col.width)
	default:
		txt := ui.Text(c, col.text(t, r)).Width(col.width).Ellipsis()
		if col.key == colTrust && r.DigestHex == "" {
			txt.Color(th.WarningColor()) // 无摘要不许演成正常
		}
	}
}

// actions 画操作列：安装 / 卸载 / 取消（**同位替换**）+ 外链 + 行级动作。
func (t *VersionTable) actions(c ui.C, r VersionRow, width float32) {
	_, downloading := t.Progress[r.Version]
	ui.Flow(c).Width(width).Shrink(1).Gap(space4).Items(ui.Center).Children(func() {
		switch {
		case downloading && t.OnCancelInstall != nil:
			// 下载中：那颗「安装」原地换成「取消」，不是旁边再多加一颗。
			if button(c, "取消", buttonInline).Outline().Clicked() {
				t.OnCancelInstall(r.Version)
			}
		case r.Installed && t.OnUninstall != nil:
			if button(c, "卸载", buttonInline).DestructiveOutline().Clicked() {
				t.OnUninstall(r.Version)
			}
		case len(r.Packages) == 0 && !r.Installed && r.Installable() && t.OnInstall != nil:
			if button(c, "安装", buttonInline).Clicked() {
				t.OnInstall(r.Version)
			}
		}
		if !downloading {
			t.eachPackage(r, func(p spec.PackageChoice, label string) {
				hint := p.SizeText
				if p.BlockedNote != "" {
					hint = p.BlockedNote
				}
				b := button(c, label, buttonInline).Disabled(p.BlockedNote != "").Tooltip(hint)
				if b.Clicked() {
					t.OnPackage(r.Version, p.Variant, r.Installed)
				}
			})
		}
		// 不可装的行没有安装钮（那是死钮）；它的拒因已经在状态列上屏。
		if r.ReleaseURL != "" && t.OnOpenURL != nil {
			url := r.ReleaseURL
			if button(c, "↗", buttonInline).Ghost().Clicked() {
				t.OnOpenURL(url)
			}
		}
		if t.OnRowAction != nil {
			for _, a := range t.RowActions {
				if a.Verb == "" || a.Label == "" {
					continue
				}
				verb, label := a.Verb, a.Label
				if button(c, label, buttonInline).Ghost().Clicked() {
					t.OnRowAction(verb, r.Version)
				}
			}
		}
	})
}

// ---- 状态档、百分比与配色 ----

// dotTier 是圆点档（P0-2 的四档，加上"不可装降级为琥珀"）。
type dotTier uint8

const (
	dotInstallable dotTier = iota // 灰
	dotInstalled                  // 绿
	dotDownloading                // 蓝
	dotFailed                     // 红
	dotBlocked                    // 琥珀
)

// tierOf 定圆点档：失败 > 下载中 > 已装/生效 > 不可装 > 可装。
func (t *VersionTable) tierOf(r VersionRow) dotTier {
	switch {
	case t.Failed[r.Version] != "":
		return dotFailed
	case t.downloading(r):
		return dotDownloading
	case r.Installed:
		return dotInstalled
	case !r.Installable():
		return dotBlocked
	default:
		return dotInstallable
	}
}

// downloading 报告这一版是不是在装（Progress 里有它的档就算）。
func (t *VersionTable) downloading(r VersionRow) bool {
	_, ok := t.Progress[r.Version]
	return ok
}

// dotColor 给圆点配色（色板全取自主题，屏面不自己调颜色值）。
func (t *VersionTable) dotColor(th *ui.Theme, r VersionRow) gfx.Color {
	switch t.tierOf(r) {
	case dotFailed:
		return th.Danger
	case dotDownloading:
		return th.Primary
	case dotInstalled:
		return th.Success
	case dotBlocked:
		return th.WarningColor()
	default:
		return th.MutedForeground
	}
}

// stateText 只描述安装状态；选择与运行由版本列独立呈现。
func (t *VersionTable) stateText(r VersionRow) string {
	switch t.tierOf(r) {
	case dotFailed:
		return "失败"
	case dotDownloading:
		return "下载中"
	case dotInstalled:
		return "已安装"
	case dotBlocked:
		return "不可安装"
	default:
		return "可安装"
	}
}

// noteText 是状态词后面那句「· 原因」（失败原因 / 拒因）；没有就空串。
func (t *VersionTable) noteText(r VersionRow) string {
	switch {
	case t.Failed[r.Version] != "":
		return "· " + t.Failed[r.Version]
	case r.BlockedNote != "":
		// 已装却装不了（本机有、上游没有那一类）：原因仍要说，但状态词不降成"不可装"。
		return "· " + r.BlockedNote
	default:
		return ""
	}
}

// factText 是状态行第二句：这一版在归墟家里的实况（跑了多久 / 占多大）。
//
// 三档口径由后端定死，界面只搬运：
//   - UptimeText 空 = 没在跑**或读不到启动时刻**（后端留空），这里就不说；
//   - InstallSizeText 空 = 没落位；"未统计完"是另一档，照原样上屏；
//   - 两者都空 → 空串 → 整行不实例化（不留空位，也不编一句"未知"）。
func (t *VersionTable) factText(r VersionRow) string {
	var out []string
	if r.UptimeText != "" {
		out = append(out, "运行时长 "+r.UptimeText)
	}
	if r.InstallSizeText != "" {
		out = append(out, "安装占用 "+r.InstallSizeText)
	}
	return strings.Join(out, " · ")
}

// capPercent 是"还没完成"时的百分比封顶值：那 1% 留给真落位，不许提前演成功。
const capPercent = 99

// percentOf 给屏显百分比：Progress 里没有这一版就不显示。
//
// 完成 = 这一版已经落位（Installed）：没完成时哪怕下载器报了 100 也只显 99；
// 完成后按 100 显（下载器最后一帧报 100 而现场已落位，就是这条规则的出口）。
func (t *VersionTable) percentOf(r VersionRow) (int, bool) {
	p, ok := t.Progress[r.Version]
	if !ok {
		return 0, false
	}
	if p < 0 {
		p = 0
	}
	if r.Installed {
		if p > 100 {
			p = 100
		}
		return p, true
	}
	if p > capPercent {
		p = capPercent
	}
	return p, true
}

// percentText 是百分比的人话档（不在下载就空串）。
func (t *VersionTable) percentText(r VersionRow) string {
	if p, ok := t.percentOf(r); ok {
		return fmt.Sprintf("%d%%", p)
	}
	return ""
}

// ---- 无障碍与说明文字 ----

// rowName 是行的无障碍名：可见列的内容逐列拼（全列版就是完整名）。
func (t *VersionTable) rowName(r VersionRow, visible []versionColumn) string {
	var out []string
	for _, col := range visible {
		if col.key == colAction {
			continue // 动作钮各自有名
		}
		if v := strings.TrimSpace(col.text(t, r)); v != "" {
			out = append(out, col.title+" "+v)
		}
	}
	return strings.Join(out, " · ")
}

// foldedValues 是被折叠列在这一行的值（进无障碍描述）。
func foldedValues(t *VersionTable, folded []versionColumn, r VersionRow) string {
	var out []string
	for _, col := range folded {
		if col.key == colAction {
			continue
		}
		out = append(out, col.title+" "+col.text(t, r))
	}
	return strings.Join(out, " · ")
}

// foldedTitles 是被折叠列的列名（画在表尾那句说明里）。
func foldedTitles(folded []versionColumn) string {
	var out []string
	for _, col := range folded {
		out = append(out, col.title)
	}
	return "已折叠列：" + strings.Join(out, "、")
}

// actionNames 是这一行画了哪些动作（无障碍名与纯文字档共用一份判断）。
func (t *VersionTable) actionNames(r VersionRow) []string {
	_, downloading := t.Progress[r.Version]
	var out []string
	switch {
	case downloading && t.OnCancelInstall != nil:
		out = append(out, "取消")
	case r.Installed && t.OnUninstall != nil:
		out = append(out, "卸载")
	case len(r.Packages) == 0 && !r.Installed && r.Installable() && t.OnInstall != nil:
		out = append(out, "安装")
	}
	if !downloading {
		t.eachPackage(r, func(p spec.PackageChoice, label string) {
			if p.BlockedNote != "" {
				label += "（" + p.BlockedNote + "）"
			}
			out = append(out, label)
		})
	}
	if r.ReleaseURL != "" && t.OnOpenURL != nil {
		out = append(out, "↗ 打开发布页")
	}
	if t.OnRowAction != nil {
		for _, a := range t.RowActions {
			if a.Verb != "" && a.Label != "" {
				out = append(out, a.Label)
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (t *VersionTable) eachPackage(r VersionRow, visit func(spec.PackageChoice, string)) {
	if t.OnPackage == nil {
		return
	}
	verb := "安装"
	if r.Installed {
		verb = "切换"
	}
	for _, p := range r.Packages {
		visit(p, verb+p.Label)
	}
}

// captionText 是标题旁那句汇总（版数 + 取数时间 + 缓存标记）；无话可说返回空串。
func (t *VersionTable) captionText() string {
	var out []string
	if len(t.Rows) > 0 {
		out = append(out, fmt.Sprintf("上游 %d 版", len(t.Rows)))
	}
	if t.FetchedAt != "" {
		out = append(out, "获取于 "+t.FetchedAt)
	}
	if t.Notice != "" {
		out = append(out, t.Notice)
	}
	if t.FromCache && (t.Notice == "" || t.FetchErr != "") {
		if t.Loading {
			out = append(out, "显示缓存列表")
		} else {
			out = append(out, "当前显示旧缓存，请在官方源恢复后刷新")
		}
	}
	// 数据目录是全表同值的一档，取第一行的（后端逐行填同一个事实；
	// 空 = 这一家没声明数据目录，整条不显示，不写"未知"占位）。
	if len(t.Rows) > 0 && t.Rows[0].DataDirText != "" {
		out = append(out, "数据目录 "+t.Rows[0].DataDirText)
	}
	return strings.Join(out, " · ")
}

const loadingVersions = "正在获取版本…"

// emptyText 先说当前取数状态，再区分失败和上游确实没有版本。
func (t *VersionTable) emptyText() string {
	switch {
	case t.Loading:
		return loadingVersions
	case t.FetchErr != "":
		// 上面的红字已经给了原因，这里只钉住"这不代表上游没有版本"。
		return "版本列表获取失败，请检查连接后重试。"
	case t.Notice != "":
		return "这份清单没有可显示的版本行。"
	case t.FetchedAt == "":
		return "尚未获取版本列表"
	case t.Source != "":
		return "上游没有任何版本记录（仓库 " + t.Source + "）"
	default:
		return "上游没有任何版本记录"
	}
}

// emptyColor 给空态配色：只有取数失败才红（纪律 5：确实没版本不转红）。
func emptyColor(th *ui.Theme, t *VersionTable) gfx.Color {
	if !t.Loading && t.FetchErr != "" {
		return th.Danger
	}
	return th.MutedForeground
}

// ---- 小工具 ----

// versionLabel 是版本列的文字：上游标签原样照显（不剥 v），没标签才退回归一版本号。
func versionLabel(r VersionRow) string {
	switch {
	case r.Tag != "":
		return r.Tag
	case r.Version != "":
		return r.Version
	default:
		return "（无版本号）"
	}
}

func dashIfEmpty(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func nonEmpty(parts ...string) []string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return out
}
