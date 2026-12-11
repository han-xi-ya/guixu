package ui

import (
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"guixu/internal/spec"
)

// 骨架判据：三页路由、侧栏分组折叠、按 id 的选中态、主题两档、键盘。
//
// 照 home_test.go 的离线驱动路子（不真开窗口也能驱动窗口），并且**至少一条走
// d.Click(x,y)**：只调 Select/GoTo 绕过点击路由的判据抓不住"点了没反应"
// （对齐清单第 4 节纪律 10，归墟上一轮正是这样把屏面当"已验证"报上去的）。

// shellDriver 是"页面 + 主题变量 + 驱动"三件套：
// 主题变量留在测试手里，切档时写回同一份，看屏面是否真的换色。
type shellDriver struct {
	d    *app.Driver
	pal  ui.Theme
	seen []Page // body 回调被调时 Shell 所在的页
}

// openShell 建一个不真开窗口的驱动，body 记录每帧自己被调时在哪一页。
func openShell(t *testing.T, s *Shell) *shellDriver {
	t.Helper()
	sd := &shellDriver{}
	s.SyncPalette(&sd.pal)
	page := ui.NewPage(ui.PageConfig{
		View: func(c ui.C) {
			s.Page(c, func(c ui.C) {
				sd.seen = append(sd.seen, s.Current())
				ui.Text(c, "body:"+s.Current().String())
			})
		},
		Theme: &sd.pal,
	})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "归墟判据", Width: 900, Height: 620}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	sd.d = driver
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	return sd
}

// navFixture 是侧栏分组的数据源：两个组、每组两条。
//
// **组名与行名都是测试造的假数据**（不是分类名也不是软件名），
// 这样"代码里不许硬编码组名"这条能被机械地看出来。
func navFixture() []NavItem {
	return []NavItem{
		{ID: "alpha", Label: "甲字号", Category: "组一"},
		{ID: "beta", Label: "乙字号", Category: "组一"},
		{ID: "gamma", Label: "丙字号", Category: "组二"},
	}
}

// paints 刷一帧并检查错误。
// backColor 取屏面上**面积最大的一块填充**的颜色 —— 那就是根铺的底色。
//
// 为什么不用 `Snapshot().Clear`：实测两档主题下 Clear 完全相同（viva 的窗口清屏色
// 不随 PageConfig.Theme 变），拿它当"主题落地了"的证据会自欺欺人。
func (sd *shellDriver) backColor(t *testing.T) gfx.Color {
	t.Helper()
	sd.paints(t)
	var best gfx.Rect
	var out gfx.Color
	for _, pr := range sd.d.Snapshot().Primitives {
		if pr.Kind != app.RectanglePrimitive {
			continue
		}
		if pr.Bounds.Width*pr.Bounds.Height > best.Width*best.Height {
			best, out = pr.Bounds, pr.Color
		}
	}
	if best.Width == 0 {
		t.Fatal("屏面上一块填充都没有 —— 底色没画")
	}
	return out
}

func (sd *shellDriver) paints(t *testing.T) {
	t.Helper()
	if err := sd.d.Paint(); err != nil {
		t.Fatal(err)
	}
}

// hitAt 按无障碍名找一条可点行的位置（点它的中心 = 走真实输入路由）。
func (sd *shellDriver) hitAt(t *testing.T, label string) (float32, float32) {
	t.Helper()
	for _, h := range sd.d.Snapshot().Hits {
		if h.Label == label && h.Bounds.Width > 0 && h.Bounds.Height > 0 {
			return h.Bounds.X + h.Bounds.Width/2, h.Bounds.Y + h.Bounds.Height/2
		}
	}
	t.Fatalf("屏面上找不到名为 %q 的可点行（命中区没画出来？）", label)
	return 0, 0
}

// click 真点一行。
func (sd *shellDriver) click(t *testing.T, label string) {
	t.Helper()
	x, y := sd.hitAt(t, label)
	if err := sd.d.Click(x, y); err != nil {
		t.Fatalf("点击 %q 失败: %v", label, err)
	}
	sd.paints(t)
}

// chosen 报告某条命中区在屏面上是不是被标成选中。
func (sd *shellDriver) chosen(t *testing.T, label string) bool {
	t.Helper()
	for _, n := range sd.d.Accessibility() {
		if n.Label == label {
			return n.Selected
		}
	}
	t.Fatalf("无障碍树里没有 %q 这一行", label)
	return false
}

// screen 取屏面全部文字。
func (sd *shellDriver) screen(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	for _, l := range sd.d.Snapshot().Labels {
		b.WriteString(l.Value)
		b.WriteString("\n")
	}
	return b.String()
}

// labelColor 取某段文字在屏面上的颜色。
func (sd *shellDriver) labelColor(t *testing.T, value string) gfx.Color {
	t.Helper()
	for _, l := range sd.d.Snapshot().Labels {
		if l.Value == value {
			return l.Color
		}
	}
	t.Fatalf("屏面上没有文字 %q", value)
	return gfx.Color{}
}

// 判据 1：三页可切，切页后 body 回调画的是对应页。
func TestShellRoutesThreePages(t *testing.T) {
	s := NewShell()
	if got := s.Current(); got != PageHome {
		t.Fatalf("新骨架默认页 = %v，要工作台", got)
	}
	sd := openShell(t, s)
	if strings.Join([]string{PageHome.String(), PageHosted.String(), PageSettings.String()}, "/") !=
		"工作台/托管/设置" {
		t.Fatal("页名与 P0-5 的三页口径不符")
	}
	if Page(0).Valid() || Page(99).Valid() || !PageHome.Valid() || !PageHosted.Valid() || !PageSettings.Valid() {
		t.Fatal("页枚举的边界不对")
	}
	if !strings.Contains(Page(0).String(), "未定义页") {
		t.Errorf("越界页没被说破，画出来会伪装成某一页：%s", Page(0).String())
	}

	for _, p := range []Page{PageSettings, PageHosted, PageHome} {
		s.GoTo(p)
		sd.paints(t)
		got := sd.seen[len(sd.seen)-1]
		if got != p {
			t.Fatalf("切到 %v 后 body 画的是 %v", p, got)
		}
		if !strings.Contains(sd.screen(t), "body:"+p.String()) {
			t.Errorf("屏面上没有 %v 页的内容：%s", p, sd.screen(t))
		}
	}
}

// 判据 2：**真实点击**侧栏行能切页（不走 Select 的后门）。
func TestClickSidebarRowSwitchesPage(t *testing.T) {
	s := NewShell()
	if err := s.SetNav(navFixture()); err != nil {
		t.Fatal(err)
	}
	sd := openShell(t, s)

	// 底部「设置」行：点它应当切到设置页，并且这一行自己显示为选中。
	sd.click(t, PageSettings.String())
	if got := s.Current(); got != PageSettings {
		t.Fatalf("点了设置行，页却没切（Current=%v）", got)
	}
	if sd.seen[len(sd.seen)-1] != PageSettings {
		t.Errorf("切页当帧 body 画的是 %v，要 %v", sd.seen[len(sd.seen)-1], PageSettings)
	}
	if !sd.chosen(t, PageSettings.String()) {
		t.Error("设置页在侧栏里没有高亮当前行")
	}
	if strings.Contains(sd.screen(t), PageHome.String()+"暂无内容") {
		t.Error("切页后还画着别的页的空态")
	}

	sd.click(t, "组一")
	// 组内一行：点它应当切到托管页，并按 id 记住是哪家。
	sd.click(t, "乙字号")
	if got := s.Current(); got != PageHosted {
		t.Fatalf("点了组内行没切到托管页（Current=%v）", got)
	}
	if got := s.Selected(); got != "beta" {
		t.Fatalf("选中态 = %q，要对象 id beta", got)
	}
	if !sd.chosen(t, "乙字号") || sd.chosen(t, "甲字号") {
		t.Error("选中高亮落错了行")
	}
}

func TestCategoryPreviewAndNarrowSelection(t *testing.T) {
	s := NewShell()
	if err := s.SetNav(navFixture()); err != nil {
		t.Fatal(err)
	}
	sd := openShell(t, s)
	if strings.Contains(sd.screen(t), "甲字号") {
		t.Fatal("工作台默认展开了分类")
	}
	sd.click(t, "组一")
	sd.click(t, "乙字号")
	sd.click(t, "组二")
	if s.Selected() != "beta" || s.Current() != PageHosted || strings.Contains(sd.screen(t), "甲字号") {
		t.Fatal("分类预览改变了页面或混入了其他分类")
	}
	if err := sd.d.ActivateWindow(); err != nil {
		t.Fatal(err)
	}
	if err := sd.d.Key(gfx.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	sd.paints(t)
	if s.Selected() != "beta" || strings.Contains(sd.screen(t), "丙字号") {
		t.Fatal("Esc 没有先关面板")
	}
	if err := sd.d.Resize(640, 440); err != nil {
		t.Fatal(err)
	}
	sd.paints(t)
	before := visualLabel(t, sd.d.Snapshot(), "body:托管").Bounds
	sd.click(t, "组二")
	if visualLabel(t, sd.d.Snapshot(), "body:托管").Bounds != before {
		t.Fatal("窄窗分类挤压了页面")
	}
	sd.click(t, "丙字号")
	if s.Selected() != "gamma" || strings.Contains(sd.screen(t), "丙字号") {
		t.Fatal("窄窗选择后未关闭分类浮层")
	}
}

// 判据 4：选中态认 id —— 改标题文字、换顺序都不该动它。
func TestSelectionFollowsIDNotLabel(t *testing.T) {
	s := NewShell()
	if err := s.SetNav(navFixture()); err != nil {
		t.Fatal(err)
	}
	sd := openShell(t, s)
	sd.click(t, "组一")
	sd.click(t, "甲字号")
	if got := s.Selected(); got != "alpha" {
		t.Fatalf("Selected = %q，要 alpha", got)
	}

	// 同一批 id，改文字并倒序（甲从第一条挪到最后一条）。
	if err := s.SetNav([]NavItem{
		{ID: "gamma", Label: "丙字号改名", Category: "组一"},
		{ID: "beta", Label: "乙字号改名", Category: "组一"},
		{ID: "alpha", Label: "甲字号改名", Category: "组一"},
	}); err != nil {
		t.Fatal(err)
	}
	sd.paints(t)
	if got := s.Selected(); got != "alpha" {
		t.Fatalf("改了标题/顺序后选中变成 %q —— 选中态按下标记的", got)
	}
	if !sd.chosen(t, "甲字号改名") {
		t.Error("屏面上高亮的不是 alpha 那一行（高亮跟着下标跑了）")
	}
	if sd.chosen(t, "乙字号改名") || sd.chosen(t, "丙字号改名") {
		t.Error("别的行也被标成选中")
	}
}

// 判据 5：深浅两档各出一帧，**屏面色板确实变了**（断言快照里的颜色，不是内部状态）。
func TestThemeModesPaintDifferentColors(t *testing.T) {
	s := NewShell()
	if err := s.SetNav(navFixture()); err != nil {
		t.Fatal(err)
	}
	if !s.SetThemeChoice(ThemeLight) {
		t.Fatal("新骨架默认就该是跟随系统，切浅色应当有变化")
	}
	if s.ThemeChoice().String() != "light" {
		t.Errorf("主题档的持久化键 = %q，要 light", s.ThemeChoice())
	}
	sd := openShell(t, s)
	sd.click(t, "组一")
	lightClear := sd.backColor(t)
	lightText := sd.labelColor(t, "甲字号")

	// 同一个驱动、同一份页面：只把色板写回同一变量，再出一帧。
	if !s.SetThemeChoice(ThemeDark) {
		t.Fatal("切深色没生效")
	}
	if !s.SyncPalette(&sd.pal) {
		t.Fatal("SyncPalette 没察觉色板变了")
	}
	if s.SyncPalette(&sd.pal) {
		t.Error("色板没变却说变了")
	}
	sd.paints(t)
	darkClear := sd.backColor(t)
	if darkClear == lightClear {
		t.Error("深浅两档的窗口底色相同 —— 主题没落到屏面上")
	}
	if sd.labelColor(t, "甲字号") == lightText {
		t.Error("深浅两档的行文字颜色相同 —— 色板没换")
	}

	// 第三档：跟随系统。系统说深色就画深色（驱动里 SetSystemAppearance 定，不依赖本机）。
	if !s.SetThemeChoice(ThemeSystem) {
		t.Fatal("切跟随系统没生效")
	}
	sd.d.SetSystemAppearance(app.AppearanceLight)
	if !s.SyncPalette(&sd.pal) {
		t.Error("系统报浅色却没把色板换回浅色（上一帧是恒深色）")
	}
	sd.d.SetSystemAppearance(app.AppearanceDark)
	if !s.SyncPalette(&sd.pal) {
		t.Fatal("系统切深色没让色板跟着变")
	}
	if !s.Dark() {
		t.Error("系统深色下 Dark() 说不是深色")
	}
	sd.paints(t)
	if got := sd.backColor(t); got != darkClear || got == lightClear {
		t.Errorf("跟随系统在系统深色下没画出深色底（Clear=%v，深=%v，浅=%v）", got, darkClear, lightClear)
	}
}

// 判据 6：Esc 回工作台；Ctrl+K 只在接了回调时吞键并当帧回调。
func TestKeyboardEscAndPaletteChord(t *testing.T) {
	s := NewShell()
	if err := s.SetNav(navFixture()); err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.OnPalette = func() { calls++ }
	sd := openShell(t, s)

	// 先走到别的页，再用 Esc 回来。
	s.GoTo(PageSettings)
	sd.paints(t)
	// 键盘事件要有"前台窗"才路由得到（实测不激活就报 `app: no focused terminal`）。
	// 这不是产品缺陷，是驱动的入场姿势 —— 真人用键盘时窗本来就是前台的。
	if err := sd.d.ActivateWindow(); err != nil {
		t.Fatalf("激活窗口失败（键盘判据无从跑）：%v", err)
	}
	if err := sd.d.Key(gfx.KeyEscape, 0); err != nil {
		t.Fatalf("Esc 没被页面接住（说明 ui.Shortcut 没接上）：%v", err)
	}
	sd.paints(t)
	if got := s.Current(); got != PageHome {
		t.Fatalf("Esc 后在 %v 页，要工作台", got)
	}

	// Ctrl+K：接上了就必须在触发当帧回调。
	if err := sd.d.Chord(gfx.ModifierControl, "k"); err != nil {
		t.Fatalf("Ctrl+K 没被页面接住：%v", err)
	}
	if calls != 1 {
		t.Fatalf("Ctrl+K 触发了 %d 次回调，要 1 次", calls)
	}
	for _, h := range sd.d.Snapshot().Hits {
		if h.Role == gfx.RoleButton && h.Label == "搜索" {
			t.Fatal("工作台已有全局搜索，侧栏不应重复提供搜索菜单")
		}
	}
}

// 判据 7：默认分组来自 spec 目录（界面里没有一家软件的名字写死在代码里）。
func TestDefaultGroupsFollowSpecCatalog(t *testing.T) {
	s := NewShell()
	all := spec.All()
	if len(all) == 0 {
		t.Skip("这台机器上一家都没登记，无现场可对照")
	}
	seen := map[string]int{}
	for _, sp := range all {
		if sp.Hidden {
			continue
		}
		name := strings.TrimSpace(sp.Category)
		if name == "" {
			name = navUncategorized
		}
		seen[name]++
	}
	groups := s.Groups()
	if len(groups) != len(seen) {
		t.Fatalf("分组数 %d ≠ spec 分类数 %d：%+v", len(groups), len(seen), groups)
	}
	for _, g := range groups {
		if g.Name != strings.TrimSpace(g.Name) || seen[g.Name] != len(g.Items) {
			t.Errorf("组 %q 的条目数与 spec 分类对不上（%+v）", g.Name, g.Items)
		}
		for _, it := range g.Items {
			if it.Label == "" || it.ID == "" {
				t.Errorf("组 %q 里有条目没名字：%+v", g.Name, it)
			}
		}
	}
	// 屏面上应当出现 spec 的中文名与分类名（数据驱动，不是常量）。
	sd := openShell(t, s)
	sd.click(t, categoryTitle(all[0].Category))
	text := sd.screen(t)
	first := all[0]
	for _, want := range []string{first.NameCN, categoryTitle(first.Category)} {
		if want != "" && !strings.Contains(text, want) {
			t.Errorf("屏面没画出 spec 来的 %q：%s", want, text)
		}
	}
}

// 判据 8：装配层的输入必须被校验 —— 死行不上屏（纪律 1）。
func TestShellRejectsDeadRows(t *testing.T) {
	s := NewShell()
	if err := s.SetRecent([]RecentItem{{ID: "a", Label: "甲", Page: PageHosted}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRecent([]RecentItem{{ID: "", Label: "没有 id"}}); err == nil {
		t.Error("空 id 的最近记录被收下了")
	}
	if err := s.SetRecent([]RecentItem{{ID: "a", Label: "甲", Page: Page(0)}}); err == nil {
		t.Error("页越界的最近记录被收下了（画出来是点了不换页的死行）")
	}
	if err := s.SetRecent([]RecentItem{{ID: "a", Label: "甲", Page: PageHome}, {ID: "a", Label: "乙", Page: PageHome}}); err == nil {
		t.Error("重复 id 被收下了")
	}
	if err := s.SetNav([]NavItem{{ID: "x", Label: "", Category: "组"}}); err == nil {
		t.Error("没有显示文字的导航项被收下了")
	}

	// 「常用与最近」整区条件实例化：一条都没有时连区标题都不画。
	if err := s.SetRecent(nil); err != nil {
		t.Fatal(err)
	}
	sd := openShell(t, s)
	if strings.Contains(sd.screen(t), navRecentSection) {
		t.Errorf("没有最近记录还画着那一区：%s", sd.screen(t))
	}
	// body 为 nil = 这一页还没接上：屏面必须明说。
	noBody := ui.NewPage(ui.PageConfig{View: func(c ui.C) { s.Page(c, nil) }, Theme: &sd.pal})
	d, err := app.NewDriver(ui.Configure(noBody, app.Config{Title: "归墟判据", Width: 900, Height: 620}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for _, l := range d.Snapshot().Labels {
		text.WriteString(l.Value)
		text.WriteString("\n")
	}
	if !strings.Contains(text.String(), "暂无内容") {
		t.Errorf("body 没接上时屏面没交代：%s", text.String())
	}
}
