package ui

// 本文件是屏面的**骨架**：单窗三页路由 + 侧栏导航 + 主题 token 单源 + 全局键盘。
// 对应 docs/前端对齐清单.md 的 P0-5（单窗三页路由与侧栏）与 P1-5（主题与 token 单源），
// 口径纪律见该文件第 4 节。
//
// 分工（硬边界）：
//
//   - Shell 只管"现在在哪一页、侧栏有哪些行、按什么色板与尺寸画"；
//   - 页面内容一律由装配层用 body 回调塞进来（清单页、托管页、设置页都是它的消费者）；
//   - **Shell 不认识任何一家软件**：分组从 spec.Spec.Category 现取，
//     组名、组数、行数全是数据，代码里没有一个分类名或软件名。
//
// 缺席一律条件实例化（纪律 9）：没有最近记录就不画那一区，没有接上的快捷键
// 就不写那一行说明 —— 不是灰着留位，也不是隐藏但仍占位。

import (
	"fmt"
	"sort"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"guixu/internal/spec"
)

// Page 是单窗里的一个页面（三页路由，见 P0-5）。
//
// 从 1 起编号：零值"没有这一页"，装配层接线漏了会被 Page.String 当场说破，
// 而不是悄悄落在工作台上（红线 A2）。
type Page int

const (
	// PageHome 是工作台：默认页，也是 Esc 的去处。
	PageHome Page = iota + 1
	// PageHosted 是一家托管页（一家一屏）。
	PageHosted
	// PageSettings 是设置页。
	PageSettings
)

// String 是页名（屏面上的行文字与标题都用它，别在调用处再拼一遍）。
func (p Page) String() string {
	switch p {
	case PageHome:
		return "工作台"
	case PageHosted:
		return "托管"
	case PageSettings:
		return "设置"
	default:
		return fmt.Sprintf("未定义页 %d", int(p))
	}
}

// Valid 报告这是不是三页之一。
func (p Page) Valid() bool { return p >= PageHome && p <= PageSettings }

// ThemeMode 是主题档。「跟随系统」不是一种颜色，是"跟着系统走"这条规则。
type ThemeMode int

const (
	// ThemeSystem 跟随系统外观（viva 的 app.SystemAppearance）。
	ThemeSystem ThemeMode = iota
	// ThemeLight 恒浅色。
	ThemeLight
	// ThemeDark 恒深色。
	ThemeDark
)

// String 是持久化用的稳定键（存进配置的取值，不随中文名变）。
func (m ThemeMode) String() string {
	switch m {
	case ThemeLight:
		return "light"
	case ThemeDark:
		return "dark"
	default:
		return "system"
	}
}

// Label 是给人看的档名（设置页用它）。
func (m ThemeMode) Label() string {
	switch m {
	case ThemeLight:
		return "浅色"
	case ThemeDark:
		return "深色"
	default:
		return "跟随系统"
	}
}

// ParseThemeMode 把持久化的键翻回档位；第二个返回值 false 表示这值不认识
// （不许折成"浅色"蒙过去，调用方自己决定回落哪一档）。
func ParseThemeMode(key string) (ThemeMode, bool) {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "system":
		return ThemeSystem, true
	case "light":
		return ThemeLight, true
	case "dark":
		return ThemeDark, true
	default:
		return ThemeSystem, false
	}
}

// RecentItem 是「常用与最近」的一行，内容由装配层喂（Shell 只负责画与选）。
type RecentItem struct {
	// ID 是对象 id（一般就是 module id）：选中态认它，不认第几行。
	ID string
	// Label 是屏面文字。
	Label string
	// Page 是点这行去哪一页（必须是三页之一，否则 SetRecent 报错）。
	Page Page
}

// NavItem 是侧栏分组里的一行。
type NavItem struct {
	// ID 是对象 id（module id）：选中态认它。
	ID string
	// Label 是屏面文字。
	Label string
	// Category 是分组名（来自 spec.Spec.Category，不是代码里的常量）。
	Category string
}

// NavGroup 是侧栏的一个分组。
type NavGroup struct {
	// Name 是组名（分类原文）。
	Name string
	// Items 是组内行（按 ID 升序）。
	Items []NavItem
}

// Shell 是三页共用的屏面骨架：当前页、侧栏开合与选中、主题档。
//
// 声明式：每一帧由 Page 重跑，Shell 自己只存"用户决定的状态"。
type Shell struct {
	accent string
	font   string
	// page 是当前页。
	page Page
	// selected 是侧栏内容行的对象 id；空 = 没有内容行被选中。
	//
	// **存 id 不存下标**（P0-5）：改标题、换顺序、别处往行列表里插东西，
	// 都不该动到选中态。
	selected     string
	category     string
	openSelected bool
	// mode 是主题档（色板不在这里存：见 Palette / SyncPalette，落地在装配层）。
	mode ThemeMode
	// nav 是装配层注入的分组数据；nil = 从 spec 目录现取。
	nav []NavItem
	// recent 是「常用与最近」；见 SetRecent（带校验）。
	recent []RecentItem

	// OnPalette 是 Ctrl+K 的回调位（面板本体是另一片切片）。
	// nil = 没接上 ⇒ 侧栏不写 Ctrl+K 那行说明，也不吞这个键（纪律 1）。
	OnPalette func()
}

// NewShell 建骨架：默认在工作台、跟随系统主题。
func NewShell() *Shell {
	return &Shell{page: PageHome, mode: ThemeSystem}
}

// Current 是当前页。
func (s *Shell) Current() Page { return s.page }

// GoTo 切页。工作台与设置页没有"页内对象"，所以清掉内容行的选中。
func (s *Shell) GoTo(p Page) {
	if !p.Valid() {
		return // 越界页不许装上去（画出来的行名会是"未定义页 N"）
	}
	s.page = p
	s.category = ""
	s.openSelected = false
	if p != PageHosted {
		s.selected = ""
	}
}

// Selected 是侧栏内容行的对象 id（空 = 没有）。
func (s *Shell) Selected() string { return s.selected }

// Selection 是"当前页 + 该页要显示的对象"，装配层的 body 照它取内容。
func (s *Shell) Selection() (Page, string) { return s.page, s.selected }

// Select 按对象 id 选中一行并去这一行所属的页。
//
// 空 id 只清选中、不换页。行的归属页由调用方给（侧栏自己知道，装配层恢复现场时也用这条）。
func (s *Shell) Select(id string, p Page) {
	s.selected = id
	s.GoTo(p)
	s.openSelected = p == PageHosted && id != ""
	if !p.Valid() {
		// GoTo 拒了越界页：选中也不该留下"高亮着一行却没换页"的假象。
		s.selected = ""
	}
}

// SetRecent 装入「常用与最近」。
//
// 不合格的行**直接拒**（空 id、空文字、越界页、id 重复）并在错误里说清第几条为什么：
// 画一行点了不会成事的死行，比少画一行糟得多（纪律 1）。
func (s *Shell) SetRecent(items []RecentItem) error {
	out := make([]RecentItem, 0, len(items))
	seen := map[string]bool{}
	for i, it := range items {
		switch {
		case it.ID == "":
			return fmt.Errorf("第 %d 条最近记录没有 id", i+1)
		case it.Label == "":
			return fmt.Errorf("第 %d 条最近记录（%s）没有显示文字", i+1, it.ID)
		case !it.Page.Valid():
			return fmt.Errorf("第 %d 条最近记录（%s）的页 %v 不存在", i+1, it.ID, it.Page)
		case seen[it.ID]:
			return fmt.Errorf("第 %d 条最近记录（%s）与前面重复", i+1, it.ID)
		}
		seen[it.ID] = true
		out = append(out, it)
	}
	s.recent = out
	return nil
}

// Recent 是「常用与最近」的行（已截到上限；装配层喂多少都不超）。
func (s *Shell) Recent() []RecentItem {
	if len(s.recent) > navRecentCap {
		return s.recent[:navRecentCap]
	}
	return s.recent
}

// SetNav 覆盖侧栏分组的数据源（nil = 回到"从 spec 目录现取"）。
//
// 装配层用它把"有更新"之类的状态行喂进来；同样带校验，不合格就报错不装。
func (s *Shell) SetNav(items []NavItem) error {
	seen := map[string]bool{}
	for i, it := range items {
		switch {
		case it.ID == "":
			return fmt.Errorf("第 %d 条导航项没有 id", i+1)
		case it.Label == "":
			return fmt.Errorf("第 %d 条导航项（%s）没有显示文字", i+1, it.ID)
		case seen[it.ID]:
			return fmt.Errorf("第 %d 条导航项（%s）与前面重复", i+1, it.ID)
		}
		seen[it.ID] = true
	}
	s.nav = items
	return nil
}

// Groups 是侧栏的分组：按组名升序，组内按 id 升序 —— 与数据来源的顺序无关，
// 这样"换一家、改个分类"不会把开合态错挂到别的组上。
func (s *Shell) Groups() []NavGroup {
	byName := map[string][]NavItem{}
	for _, it := range s.navItems() {
		name := strings.TrimSpace(it.Category)
		if name == "" {
			name = navUncategorized // 没填分类的直说"没分类"，不折进别的组
		}
		byName[name] = append(byName[name], it)
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	groups := make([]NavGroup, 0, len(names))
	for _, name := range names {
		items := append([]NavItem(nil), byName[name]...)
		sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
		groups = append(groups, NavGroup{Name: name, Items: items})
	}
	return groups
}

// navItems 是分组的数据源：装配层注入的优先，否则现从 spec 目录派生。
func (s *Shell) navItems() []NavItem {
	if s.nav != nil {
		return s.nav
	}
	all := spec.All()
	out := make([]NavItem, 0, len(all))
	for _, sp := range all {
		if sp.Hidden {
			continue // Hidden 的口径是"默认不上屏、搜索仍可达"（红线 A9）
		}
		out = append(out, NavItem{ID: sp.ID, Label: sp.NameCN, Category: sp.Category})
	}
	return out
}

// ThemeChoice 是当前主题档（装配层据此写配置、也据此翻译 PageConfig）。
func (s *Shell) ThemeChoice() ThemeMode { return s.mode }

// SetThemeChoice 换主题档，返回是否真的变了。
//
// 变了之后调用方要把新色板写回自己那份 PageConfig.Theme（见 SyncPalette），
// 下一帧屏面就换色，不需要重建页面。
func (s *Shell) SetThemeChoice(m ThemeMode) bool {
	if m == s.mode {
		return false
	}
	s.mode = m
	return true
}

// Palette 是当前主题档解析出的色板 —— 深浅两档都只从这里出，组件里不许另有颜色。
//
// 「跟随系统」在系统不说的时候按浅色画：与 viva 自己的口径一致
// （PageConfig.Appearance 报 unknown 时也落浅色），不是猜一个。
func (s *Shell) Palette() ui.Theme {
	dark := s.Dark()
	t := visualTheme(dark)
	applyAccent(&t, s.accent, dark)
	return t
}

// Dark 报告当前档该不该按深色画。
func (s *Shell) Dark() bool {
	return s.mode == ThemeDark ||
		(s.mode == ThemeSystem && app.SystemAppearance() == app.AppearanceDark)
}

// SyncPalette 把当前档的色板写进调用方持有的那份主题，返回是否变了。
//
// 装配层这样接（**切主题不需要重建页面**）：
//
//	var pal gfx.Theme
//	sh.SyncPalette(&pal)
//	// viva 每帧现取这个值，所以下面切档只改 pal，不换页面。
//	page := ui.NewPage(ui.PageConfig{
//		View:  func(c ui.C) { sh.Page(c, body) },
//		Theme: &pal,
//	})
//
// 传同一个地址进去即可：viva 读的是 PageConfig.Theme 指向的值，不是快照。
func (s *Shell) SyncPalette(into *ui.Theme) bool {
	want := s.Palette()
	if *into == want {
		return false
	}
	*into = want
	return true
}

// Page 画屏面骨架：左边侧栏，右边 body 传入的页面内容。
//
// 侧栏先声明、body 后声明，所以点侧栏行换页在**同一帧**就生效。
// body 为 nil 表示这一页还没接上：屏面明说，不留一块看起来像内容的空白（纪律 3）。
func (s *Shell) Page(c ui.C, body func(ui.C)) {
	// 每帧现取上下文的色板（装配层已经把 Shell 的那份放进 PageConfig.Theme）；
	// 「跟随系统」档因此也自动跟着系统走，不需要额外刷新逻辑。
	tk := tokensFor(*c.Theme())
	s.handleKeys(c)

	// 根必须**自己铺一层主题底色**：viva 的窗口 Clear 不跟着 PageConfig.Theme 走
	// （实测深浅两档 `Snapshot().Clear` 完全相同）—— 不铺这一层，
	// "主题切了"就只有内部状态知道，屏面上看不出来，判据也就无从证明它落了地。
	//
	// 底色之上叠一层主色极淡的竖向渐变（Surface → SurfaceDeep）：侧栏与页面同底色、
	// 同渐变且等高，两边接得上、看不出缝（机主要求：不许有两块皮的色差）。
	ui.Row(c).Fill().Background(tk.Surface).Gradient(ui.ToBottom, tk.Surface, tk.SurfaceDeep).Children(func() {
		s.sidebar(c, tk)
		page := ui.Column(c).Grow(1).Pad(tk.Pad).Gap(tk.Gap)
		page.Children(func() {
			if body == nil {
				ui.Text(c, s.page.String()+"暂无内容").Color(tk.TextMuted)
				return
			}
			body(c)
		})
	})
}

// handleKeys 是全局键盘：Esc 回工作台；Ctrl+K 只在接上回调时才吞这个键。
func (s *Shell) handleKeys(c ui.C) {
	if ui.Shortcut(c, gfx.Modifiers(0), "escape") {
		if s.category != "" {
			s.category = ""
		} else {
			s.GoTo(PageHome)
		}
	}
	if s.OnPalette != nil && ui.Shortcut(c, ui.Ctrl, "k") {
		s.OnPalette()
	}
}

func railButton(c ui.C, tk Token, label string, named, selected bool) bool {
	key := c.Key(label)
	box := ui.Row(key).Size(rowHeight, rowHeight).Items(ui.Center).Justify(ui.Center).Radius(tk.Radius)
	if named {
		box = box.FillWidth().PadX(space8).Gap(space8).Justify(ui.Start)
	}
	ink := tk.RowText
	if selected {
		box.Background(tk.RowSelected)
		ink = tk.RowSelectedText
	}
	box = navInteraction(box, tk, selected)
	box.HitWith(ui.ID(key), label, gfx.HitOptions{Role: gfx.RoleButton, Selected: selected})
	box.Tooltip(label)
	icon, ok := navGlyphs[label]
	if !ok {
		icon = folderGlyph
	}
	box.Children(func() {
		ui.Icon(key, icon).Size(20, 20).Shrink(0).Color(ink)
		if named {
			ui.Text(key, label).Color(ink).Ellipsis().Grow(1)
		}
	})
	return box.Clicked()
}

func (s *Shell) sidebar(c ui.C, tk Token) {
	groups := s.Groups()
	narrow := c.Bounds().Width < 900
	if s.openSelected {
		s.openSelected = false
		if !narrow {
			for _, g := range groups {
				for _, it := range g.Items {
					if it.ID == s.selected {
						s.category = g.Name
						break
					}
				}
			}
		}
	}
	side := ui.Column(c.Key("rail")).Width(railWidthFor(c.Bounds().Width)).Shrink(0).FillHeight().Pad(space8).
		Items(ui.Center).Gap(tk.RowGap).Background(tk.Sidebar).Gradient(ui.ToBottom, tk.Surface, tk.SurfaceDeep)
	side.Children(func() {
		if railButton(c, tk, PageHome.String(), !narrow, s.page == PageHome && s.category == "") {
			s.GoTo(PageHome)
		}
		ui.Scroll(c.Key("categories")).FillWidth().Basis(0).Grow(1).Children(func() {
			ui.Column(c).FillWidth().Items(ui.Center).Gap(tk.RowGap).Children(func() {
				for _, g := range groups {
					title := categoryTitle(g.Name)
					if railButton(c.Key("category:"+g.Name), tk, title, !narrow, s.category == g.Name) {
						if s.category == g.Name {
							s.category = ""
						} else {
							s.category = g.Name
						}
					}
				}
			})
		})
		if len(s.Recent()) > 0 && railButton(c, tk, navRecentSection, !narrow, s.category == recentPanel) {
			if s.category == recentPanel {
				s.category = ""
			} else {
				s.category = recentPanel
			}
		}
		if railButton(c, tk, PageSettings.String(), !narrow, s.page == PageSettings && s.category == "") {
			s.GoTo(PageSettings)
		}
	})
	if s.category == "" {
		return
	}
	panel := func() {
		title := categoryTitle(s.category)
		if s.category == recentPanel {
			title = navRecentSection
		}
		ui.Column(c.Key("category-panel")).Width(navPanelWidth).Shrink(0).FillHeight().Pad(space8).
			Background(tk.Sidebar).Gradient(ui.ToBottom, tk.Surface, tk.SurfaceDeep).
			Draw(func(d *ui.DrawContext) { d.Canvas.Block(d.Rect) }).Children(func() {
			ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
				ui.Text(c, title).Bold().Grow(1).Color(tk.RowText)
				if railButton(c, tk, "关闭分类面板", false, false) {
					s.category = ""
				}
			})
			ui.Scroll(c.Key("items:" + s.category)).FillWidth().Grow(1).Children(func() {
				ui.Column(c).FillWidth().Children(func() {
					if s.category == recentPanel {
						for _, it := range s.Recent() {
							s.navRow(c, tk, navRow{id: it.Label, object: it.ID, target: it.Page})
						}
						return
					}
					for _, g := range groups {
						if g.Name != s.category {
							continue
						}
						for _, it := range g.Items {
							s.navRow(c, tk, navRow{id: it.Label, object: it.ID, target: PageHosted})
						}
						break
					}
				})
			})
		})
	}
	if narrow {
		r := c.Bounds()
		r.X += navRailWidth
		r.Width = navPanelWidth
		ui.Overlay(c, ui.OverlaySpec{Band: ui.LayerPaneChrome, Bounds: r}).Children(panel)
	} else {
		panel()
	}
}

// navRow 是一条侧栏行的描述。
type navRow struct {
	// id 是屏面文字，同时是无障碍名。
	id string
	// object 是这一行指向的对象 id（空 = 页行）。选中态认它。
	object string
	// target 是点这行去哪一页。
	target Page
}

// navRow 画一行并处理点击。
func (s *Shell) navRow(c ui.C, tk Token, row navRow) {
	chosen := s.page == row.target && s.selected == row.object
	key := c.Key(row.object)
	box := ui.Row(key).Gap(tk.InnerGap).Items(ui.Center).
		MinHeight(rowHeight).PadX(tk.PadX).Radius(tk.Radius)
	if chosen {
		box.Background(tk.RowSelected)
	}
	box = navInteraction(box, tk, chosen)
	box.HitWith(ui.ID(key), row.id, gfx.HitOptions{Role: gfx.RoleButton, Selected: chosen})
	// 二栏行的悬浮简介：托管/登记条目带上游说明与怪癖提醒；
	// 内置功能页没登记 spec，行文本自明，不硬造提示。（Tooltip 认 Hit
	// 身份，必须挂在 HitWith 之后。）
	if sp, ok := spec.Get(row.object); ok && sp.Description != "" {
		hint := sp.Description
		if q := quirksText(sp); q != "" {
			hint += "\n" + q
		}
		box = box.Tooltip(hint)
	}
	box.Children(func() {
		marker := ui.Row(c).Size(space4, space16).Shrink(0).Radius(radiusPill)
		if chosen {
			marker.Background(tk.FocusRing)
		}
		ListLogo(c, row.object)
		label := ui.Text(c, row.id).Grow(1).Ellipsis().Color(tk.RowText)
		if chosen {
			label.Color(tk.RowSelectedText).Bold()
		}
	})
	if box.Clicked() {
		s.Select(row.object, row.target)
	}
}

// 分类目录单源（机主 2026-12-11 重排）：侧栏一栏只留五组——
// 影音/效率并入桌面，网络应用与内置网络功能页合组，投屏/远控自成一组。
var categoryTitles = map[string]string{
	"desktop": "桌面影音", "developer": "开发工具", "mirror": "投屏互联",
	"network": "网络工具", "system": "系统工具",
}

func categoryTitle(key string) string {
	if title, ok := categoryTitles[key]; ok {
		return title
	}
	return key
}

func navInteraction(box ui.Box, tk Token, selected bool) ui.Box {
	hover, pressed := tk.RowHover, tk.RowSelected
	if selected {
		hover = tk.FocusRing.WithAlpha(0.08).Over(tk.RowSelected)
		pressed = tk.FocusRing.WithAlpha(0.18).Over(tk.RowSelected)
	}
	return box.Transition().
		Hover(ui.Look{}.Background(hover)).
		Pressed(ui.Look{}.Background(pressed)).
		Focus(ui.Look{}.Ring(tk.Ring, tk.FocusRing))
}

// arrow 是折叠箭头：开=向下，合=向右（与组内行在不在屏上一致）。
func arrow(collapsed bool) string {
	if collapsed {
		return "▸"
	}
	return "▾"
}

// ── token 单源（P1-5）────────────────────────────────────────────────
//
// 设计档见对齐清单 §10。颜色通过主题语义槽给 viva 自带控件和产品控件共用。

// Token 是页面骨架用的语义尺寸与色位；各档的原值在下面。
type Token struct {
	// Surface 是窗口底（页面区）。
	Surface ui.Color
	// Sidebar 是侧栏面：与 Surface **同色**（机主要求两块皮不许有色差），
	// 栏的边界由行的悬停/选中态表示，不靠底色分块。
	Sidebar ui.Color
	// SurfaceDeep 是背景渐变的下端（主色极淡一层压在 Surface 上）；
	// 页面底与侧栏共用它，且两边同高，所以渐变严丝合缝地接在一起。
	SurfaceDeep ui.Color
	// Rule 是分隔线。
	Rule ui.Color
	// RowText 是行的静止文字。
	RowText ui.Color
	// RowHover 是行上悬停的底。
	RowHover ui.Color
	// RowSelected 是选中行的底，RowSelectedText 是其上的文字。
	RowSelected     ui.Color
	RowSelectedText ui.Color
	// TextMuted 是次要文字（组名计数、区标题、快捷键说明）。
	TextMuted ui.Color
	// FocusRing 是焦点环的颜色。
	FocusRing ui.Color

	// SidebarWidth 是侧栏宽。
	SidebarWidth float32
	// Gap 是大区块之间的间隔，RowGap 是侧栏行之间，InnerGap 是一行之内的元素之间。
	Gap      float32
	RowGap   float32
	InnerGap float32
	// Pad 是窗口内边距，PadX 是侧栏行的横向内边距。
	Pad  float32
	PadX float32
	// Indent 是组内行相对组头的缩进。
	Indent float32
	// Radius 是控件圆角，Ring 是焦点环宽度。
	Radius float32
	Ring   float32
	// TextSection 是小标题/次要文字字号（正文与标题用主题默认的 FontSizeM/L）。
	TextSection float32
}

const (
	navRailWidth  = 64
	navPanelWidth = 200
	recentPanel   = "\x00recent"
	// navRecentCap 是「常用与最近」最多几条（对齐清单 §8.1：6 条）。
	navRecentCap = 6
)

const (
	font10 = 10
	font11 = 11
	font12 = 12
	font13 = 13
	font16 = 16
	font18 = 18
	font22 = 22

	space4  = 4
	space8  = 8
	space12 = 12
	space16 = 16
	space24 = 24

	radius4    = 4
	radius6    = 6
	radius8    = 8
	radius12   = 12
	radius16   = 16
	radiusPill = 999

	inputHeight = 36
	rowHeight   = 40
	focusWidth  = 2
)

// 侧栏的固定文字（**不是**分组名：分组名一律从 spec.Spec.Category 现取）。
const (
	navRecentSection = "常用与最近"
	// navUncategorized 是分类留空时的组名：直说"没分类"，不折进别的组。
	navUncategorized = "未分类"
)

// tokensFor 从一份主题表出发算出这张 token 表。
func tokensFor(t ui.Theme) Token {
	m := t.Metrics
	return Token{
		Surface:         t.Background,
		Sidebar:         activeChrome,
		SurfaceDeep:     activeSurfaceDeep,
		Rule:            t.Border,
		RowText:         t.Foreground,
		RowHover:        activeChromeHover,
		RowSelected:     t.Accent,
		RowSelectedText: t.AccentForeground,
		TextMuted:       t.MutedForeground.WithAlpha(0.82).Over(t.Foreground),
		FocusRing:       t.Ring,

		SidebarWidth: navRailWidth,
		Gap:          space16,
		RowGap:       space4,
		InnerGap:     space8,
		Pad:          space16,
		PadX:         space8,
		Indent:       space12,
		Radius:       radius8,
		Ring:         focusWidth,
		TextSection:  m.ScaledText(font12),
	}
}

// visualTheme 按明暗分别设置同一组语义槽。状态色也作文字使用，
// 所以不能直接用浅背景上对比度不足的亮绿或亮橙。
func visualTheme(dark bool) ui.Theme {
	t := ui.LightTheme()
	if dark {
		t = ui.DarkTheme()
		t.Success = gfx.RGB24(0x74daa9)
		t.Warning = gfx.RGB24(0xf5c778)
		t.Danger = gfx.RGB24(0xffa0a3)
		t.DangerForeground = gfx.RGB24(0x481219)
	} else {
		t.Success = gfx.RGB24(0x146044)
		t.Warning = gfx.RGB24(0x794600)
		t.Danger = gfx.RGB24(0xa52237)
		t.DangerForeground = t.Background
	}
	t.Metrics = gfx.Metrics{
		ControlHeight: inputHeight, RadiusControl: radius8, RadiusSurface: radius12,
		FontSizeS: font12, FontSizeM: font13, FontSizeL: font22,
		PadControlX: space12, PadSurface: space16, GapItem: space8,
	}
	return t
}

type buttonSize uint8

const (
	buttonToolbar buttonSize = 30
	buttonPrimary buttonSize = 34
	buttonInline  buttonSize = 24
)

func button(c ui.C, label string, size buttonSize) ui.Box {
	font, pad, radius := float32(font13), float32(space12), float32(radius8)
	if size == buttonInline {
		font, pad, radius = font12, space8, radius6
	}
	return ui.Button(c, label).Height(float32(size)).PadX(pad).Radius(radius).
		FontSize(c.Theme().Metrics.ScaledText(font)).ButtonRecipe(buttonLook)
}

func buttonLook(t gfx.Theme, variant components.ButtonVariant, state gfx.State) components.ButtonLook {
	look := components.ButtonRecipe(t, variant, state)
	if !state.Disabled && variant == components.ButtonDefault {
		// 保持底色不透明：浅色主钮减透明度会变浅，白字按下时会变得难读。
		look.Background = t.Primary
		switch {
		case state.Pressed:
			look.Background = t.Foreground.WithAlpha(0.15).Over(t.Primary)
		case state.Hovered:
			look.Background = t.Foreground.WithAlpha(0.08).Over(t.Primary)
		}
	}
	if state.FocusVisible && !state.Invalid {
		look.Ring = t.Ring
	}
	return look
}

type badgeTone uint8

const (
	badgeNeutral badgeTone = iota
	badgeAccent
	badgeWarning
	badgeDanger
)

// ButtonSize and BadgeTone expose the hosted-page styling kit so page owners in
// cmd/guixu share one button/badge language instead of native defaults.
type ButtonSize = buttonSize

const (
	ButtonToolbar ButtonSize = buttonToolbar
	ButtonPrimary ButtonSize = buttonPrimary
	ButtonInline  ButtonSize = buttonInline
)

type BadgeTone = badgeTone

const (
	BadgeNeutral BadgeTone = badgeNeutral
	BadgeAccent  BadgeTone = badgeAccent
	BadgeWarning BadgeTone = badgeWarning
	BadgeDanger  BadgeTone = badgeDanger
)

// Button is the exported face of the styled button recipe.
func Button(c ui.C, label string, size ButtonSize) ui.Box { return button(c, label, size) }

// Badge is the exported face of the status chip.
func Badge(c ui.C, label string, tone BadgeTone) ui.Box { return badge(c, label, tone) }

func badge(c ui.C, label string, tone badgeTone) ui.Box {
	t := c.Theme()
	background, foreground := t.Hover, t.Foreground
	switch tone {
	case badgeAccent:
		// 状态 chip 绿档：软底 + 状态色字（旧实现chip-positive 口径）。
		foreground = t.Success
		background = foreground.WithAlpha(0.10).Over(t.Card)
	case badgeWarning:
		foreground = t.WarningColor()
		background = foreground.WithAlpha(0.10).Over(t.Card)
	case badgeDanger:
		foreground = t.Danger
		background = foreground.WithAlpha(0.10).Over(t.Card)
	}
	return ui.Text(c, label).FontSize(t.Metrics.ScaledText(font11)).Weight(gfx.WeightMedium).
		Color(foreground).Background(background).PadX(space8).PadY(2).Radius(radius6)
}
