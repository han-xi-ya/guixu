package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

// 设置页的屏面判据（离线驱动，全部走 **d.Click 的真实输入路由**）。
//
// 为什么这里不学 home_test 那样用 Select() 置位：设置页的每一处状态都是
// "点一下就该变"的分段/开关/按钮，用程序置位等于把要验的东西绕过去
// （红线 A8：判据绿≠能用，上一轮就是这么骗过自己的）。

// openSettings 建一个不真开窗口的设置页驱动（窗口开高一点：屏底截断是缺陷）。
func openSettings(t *testing.T, p *SettingsPanel) *app.Driver {
	t.Helper()
	page := ui.NewPage(ui.PageConfig{View: p.Page})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{
		Title: "归墟 设置", Width: 980, Height: 1400,
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	return driver
}

// nodeWith 按角色 + 标签找无障碍节点（标签空 = 只要角色匹配的第一个）。
func nodeWith(t *testing.T, d *app.Driver, role gfx.Role, label string) (app.AccessNode, bool) {
	t.Helper()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	for _, n := range d.Accessibility() {
		if n.Role == role && (label == "" || n.Label == label) {
			return n, true
		}
	}
	return app.AccessNode{}, false
}

// clickNode 点一个无障碍节点的中心（找不到就 fatal —— 静默跳过等于没测）。
func clickNode(t *testing.T, d *app.Driver, role gfx.Role, label string) app.AccessNode {
	t.Helper()
	n, ok := nodeWith(t, d, role, label)
	if !ok {
		t.Fatalf("屏面上找不到 %v %q —— 该画的没画出来", role, label)
	}
	if err := d.Click(n.Bounds.X+n.Bounds.Width/2, n.Bounds.Y+n.Bounds.Height/2); err != nil {
		t.Fatalf("点击 %q 失败: %v", label, err)
	}
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	return n
}

// buttonLabels 屏面上现有的按钮（按无障碍树，不看返回值）。
func buttonLabels(t *testing.T, d *app.Driver) []string {
	t.Helper()
	var out []string
	for _, n := range d.Accessibility() {
		if n.Role == gfx.RoleButton {
			out = append(out, n.Label)
		}
	}
	return out
}

// lineWith 取屏面上第一行以 prefix 开头的文字（把"某一行"从整屏里择出来判）。
func lineWith(t *testing.T, d *app.Driver, prefix string) string {
	t.Helper()
	for _, line := range strings.Split(screenText(t, d), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), prefix) {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

// waitText 轮询刷帧直到屏面出现 want（后台动作的结果经通道回流，
// 界面每帧 drain 一次——测试也要按"下一帧才有结果"的节奏读屏）。
func waitText(t *testing.T, d *app.Driver, want string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := d.Paint(); err != nil {
			t.Fatal(err)
		}
		text := screenText(t, d)
		if strings.Contains(text, want) {
			return text
		}
		if time.Now().After(deadline) {
			t.Fatalf("屏面等不到 %q：\n%s", want, text)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestBoundaryStatementVisible(t *testing.T) {
	p := NewSettings(t.TempDir())
	d := openSettings(t, p)
	text := screenText(t, d)
	if !strings.Contains(text, BoundaryStatement) {
		t.Fatalf("屏面上没有产品边界声明：\n%s", text)
	}
	// 声明与屏面文案同源（不许一份常量一份硬码，改一处漏一处）。
	if !strings.Contains(BoundaryStatement, "不改系统主题") || !strings.Contains(BoundaryStatement, "仅安装通过校验的软件包") {
		t.Errorf("边界声明本身缺了承诺：%q", BoundaryStatement)
	}
}

// 判据 2：配色三档 —— 真实点击换档、选中态跟着变、并且**落到磁盘**。
//
// 选中态同时验两处：无障碍树上的 Selected（屏幕阅读器读到的）与
// "当前档位：…"那行文字（人眼看到的），二者必须一致。
func TestThemeSegmentsClickPersists(t *testing.T) {
	root := t.TempDir()
	p := NewSettings(root)
	if got := p.Theme(); got != ledger.ThemeSystem {
		t.Fatalf("默认档不是跟随系统，而是 %q", got)
	}
	d := openSettings(t, p)
	clickNode(t, d, gfx.RoleButton, "外观主题") // 配色分段住在外观主题页（总览已并入常规偏好）

	wanted := []string{"浅色", "深色", "跟随系统"}
	states := map[string]string{
		"浅色":   ledger.ThemeLight,
		"深色":   ledger.ThemeDark,
		"跟随系统": ledger.ThemeSystem,
	}
	for _, label := range wanted {
		// 先确认这一段三档都在屏面上，且只有当前那一档是选中的。
		var selectedNow []string
		for _, want := range wanted {
			n, ok := nodeWith(t, d, gfx.RoleTab, want)
			if !ok {
				t.Fatalf("屏面上没有配色档位 %q（分段控件没画全）", want)
			}
			if n.Selected {
				selectedNow = append(selectedNow, want)
			}
		}
		if len(selectedNow) != 1 {
			t.Errorf("点 %q 之前选中态是 %v —— 必须恰好一段选中", label, selectedNow)
		}
		if got := lineWith(t, d, "当前配色："); got != "当前配色："+selectedNow[0] {
			t.Errorf("文字说 %q，无障碍说选中 %v —— 两处口径分叉了", got, selectedNow)
		}
		if selectedNow[0] == label {
			// 已经是它了：换个别的，保证这条判据真的走过点击。
			continue
		}

		clickNode(t, d, gfx.RoleTab, label)
		if got := p.Theme(); got != states[label] {
			t.Errorf("点了 %q 之后模型档位是 %q，期望 %q", label, got, states[label])
		}
		n, ok := nodeWith(t, d, gfx.RoleTab, label)
		if !ok || !n.Selected {
			t.Errorf("点了 %q 之后它的选中态没起来：%+v", label, n)
		}
		for _, other := range wanted {
			if other == label {
				continue
			}
			if m, _ := nodeWith(t, d, gfx.RoleTab, other); m.Selected {
				t.Errorf("点了 %q，%q 却还标着选中", label, other)
			}
		}
		if got := lineWith(t, d, "当前配色："); got != "当前配色："+label {
			t.Errorf("点击后文字没跟上：%q", got)
		}
		// 端到端：屏面点完，磁盘上读回来必须是同一档（不许只改内存）。
		back, err := ledger.ReadPrefs(root)
		if err != nil {
			t.Fatal(err)
		}
		if back.Theme != states[label] {
			t.Errorf("点了 %q 但盘上存的是 %q", label, back.Theme)
		}
	}
	// 落盘不留临时文件残骸。
	entries, err := os.ReadDir(filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "prefs.json" {
			t.Errorf("state 目录留了残骸：%s", e.Name())
		}
	}
	// 屏面回执要说写到哪儿了（改了没存住必须看得见）。
	if !strings.Contains(screenText(t, d), "已写入") {
		t.Errorf("屏面没有落盘回执：\n%s", screenText(t, d))
	}
}

// 判据 3：**回调为 nil 时对应钮整件不出现**（红线 A3：死按钮比没按钮更坏），
// 而且空白要自己说清为什么没有（纪律 3）。
func TestUnwiredCallbacksDrawNoButtons(t *testing.T) {
	p := NewSettings(t.TempDir())
	d := openSettings(t, p)

	sections := []string{"存储目录", "关于与更新", "常规偏好"}
	collect := func() (labels, text string) {
		for _, section := range sections {
			clickNode(t, d, gfx.RoleButton, section)
			labels += "|" + strings.Join(buttonLabels(t, d), "|")
			text += "\n" + screenText(t, d)
		}
		return
	}
	got, text := collect()
	for _, label := range []string{"检查更新", "开启自启", "关闭自启"} {
		if strings.Contains(got, label) {
			t.Errorf("没接线却画了死按钮 %q（现有钮：%s）", label, got)
		}
	}
	for _, want := range []string{"更新检查不可用", "当前无法更改启动项"} {
		if !strings.Contains(text, want) {
			t.Errorf("屏面没说明为什么没有那件能力（缺 %q）：\n%s", want, text)
		}
	}
	// 接线之后同样的钮必须出现（同一条判据的反面，防"永远不画"糊过去）。
	p.OnOpenDataDir = func(string) error { return nil }
	p.OnCheckUpdate = func() (UpdateOutcome, string) { return UpdateUpToDate, "" }
	p.OnSetAutostart = func(bool) error { return nil }
	d = openSettings(t, p)
	joined, _ := collect()
	for _, label := range []string{"检查更新", "开启自启", "关闭自启"} {
		if !strings.Contains(joined, label) {
			t.Errorf("接了线却没画 %q（现有钮：%s）", label, joined)
		}
	}
}

// 判据 4：自启三档各出一帧，尤其「读不到」≠「关」。
func TestAutostartThreeTiers(t *testing.T) {
	type tierCase struct {
		name    string
		view    AutostartView
		want    string
		notWant string
	}
	cases := []tierCase{
		{"开", AutostartView{Tier: AutostartOn, Exe: `C:\归墟\guixu.exe`}, `开 · 指向 C:\归墟\guixu.exe`, "未确认"},
		{"关", AutostartView{Tier: AutostartOff}, "关 · 未检测到归墟启动项", "未确认"},
		{"读不到", AutostartView{Tier: AutostartUnreadable, Note: "打开 Run 键失败：拒绝访问"}, "未确认 · 无法读取启动项状态：打开 Run 键失败：拒绝访问", "关 ·"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := NewSettings(t.TempDir())
			p.Autostart = tc.view
			d := openSettings(t, p)
			clickNode(t, d, gfx.RoleButton, "常规偏好")
			line := lineWith(t, d, "实际状态：")
			if line == "" {
				t.Fatalf("屏面上没有自启回读那一行：\n%s", screenText(t, d))
			}
			if !strings.Contains(line, tc.want) {
				t.Errorf("这一档话术不对：\n got  %s\n want %s", line, tc.want)
			}
			if strings.Contains(line, tc.notWant) {
				t.Errorf("%q 档里冒出了 %q（状态词互混）：%s", tc.name, tc.notWant, line)
			}
		})
	}
	// 漏接线（零值）必须是「未确认」而不是「关」—— 默认值不许替机主做决定。
	if got := (AutostartView{}).Text(); !strings.Contains(got, "未确认") || strings.Contains(got, "关") {
		t.Errorf("没填的自启视图话术是 %q —— 零值该按读不到说", got)
	}
	// 映射单源：失败原文优先于 found=false（有错误就不许折成"关"）。
	if v := AutostartRead("", false, "注册表打不开"); v.Tier != AutostartUnreadable {
		t.Errorf("读失败被折成了 %v", v.Tier)
	}
	if v := AutostartRead(`"C:\归墟\guixu.exe" --minimized`, true, ""); v.Tier != AutostartOn ||
		v.Exe != `C:\归墟\guixu.exe` || !strings.Contains(v.Text(), "指向 C:\\归墟\\guixu.exe") {
		t.Errorf("开档的指向没读出来：%+v %q", v, v.Text())
	}
	if v := AutostartRead("", false, ""); v.Tier != AutostartOff {
		t.Errorf("确实没有该项时该说关：%+v", v)
	}
}

// 判据 5：六档话术做成表 —— 除"已是最新"那一档，任何一档都不许出现这四个字；
// 并且每一档都要能经真实点击上屏。
func TestUpdateOutcomesTable(t *testing.T) {
	tiers := UpdateTiers()
	if len(tiers) != 6 {
		t.Fatalf("检查更新该有六档，实际 %d 档：%v", len(tiers), tiers)
	}
	seenHead := map[string]bool{}
	for _, o := range tiers {
		head, note := o.Text(), o.Note()
		if head == "" || note == "" {
			t.Errorf("%d 档话术缺件：head=%q note=%q", o, head, note)
		}
		if seenHead[head] {
			t.Errorf("两档共用一句标题：%q", head)
		}
		seenHead[head] = true
		if o != UpdateUpToDate && strings.Contains(head+note, "已是最新") {
			t.Errorf("%q 档的话术里说了「已是最新」：%s —— %s", head, head, note)
		}
	}
	// 后三档是"说不清"，一律不给新旧结论。
	for _, o := range []UpdateOutcome{UpdateEmptyRelease, UpdateUnreachable, UpdateUncomparable} {
		if o.GivesVerdict() {
			t.Errorf("%q 档被标成能下结论了", o.Text())
		}
	}
	// 表里没登记的档位不许落到任何现成话术上。
	if got := UpdateOutcome(99); got.Text() == UpdateUpToDate.Text() {
		t.Error("陌生档位撞上了「已是最新」")
	}

	// 每一档走一次真实点击上屏。
	for _, o := range tiers {
		t.Run(o.Text(), func(t *testing.T) {
			want := o
			p := NewSettings(t.TempDir())
			p.OnCheckUpdate = func() (UpdateOutcome, string) { return want, "测试补来的事实" }
			d := openSettings(t, p)
			clickNode(t, d, gfx.RoleButton, "关于与更新")
			// 没查之前不许先出现任何结论行。
			if lineWith(t, d, "详情：") != "" {
				t.Error("还没点检查更新就有结果了")
			}
			clickNode(t, d, gfx.RoleButton, "检查更新")
			text := waitText(t, d, want.Text())
			if !strings.Contains(text, "详情：测试补来的事实") {
				t.Errorf("补充事实没上屏：\n%s", text)
			}
			if want != UpdateUpToDate && strings.Contains(text, "已是最新") {
				t.Errorf("%q 档把屏面说成了「已是最新」：\n%s", want.Text(), text)
			}
			if !want.GivesVerdict() && !strings.Contains(text, "无法判断") {
				t.Errorf("%q 档没明说这一档判不了：\n%s", want.Text(), text)
			}
		})
	}
}

// 判据 6：预检一行说清"几家 / 几条漂移"，且**账读不出来 ≠ 没装**。
func TestPreflightLines(t *testing.T) {
	root := t.TempDir()
	// 一家都不存在：账读得出（空账）→ 0 家 0 条，这是事实不是故障。
	got := PreflightHome(root)
	if !got.LedgerKnown || !got.DriftKnown || got.Families != 0 || got.Drift != 0 {
		t.Errorf("空根的预检不对：%+v", got)
	}
	if !strings.Contains(got.Line(), "已记录 0 项软件") {
		t.Errorf("空根话术不对：%s", got.Line())
	}

	// 落一家并造出现场 → 1 家 0 条。
	seed(t, root, "airsnip", "1.1.2", ledger.KindFetch, true)
	got = PreflightHome(root)
	if !got.LedgerKnown || got.Families != 1 {
		t.Fatalf("账里该有一家：%+v", got)
	}
	if !got.DriftKnown || got.Drift != 0 {
		t.Errorf("现场齐着却报了漂移：%+v", got)
	}
	if !strings.Contains(got.Line(), "已记录 1 项软件") || !strings.Contains(got.Line(), "安装异常 0 条") {
		t.Errorf("话术没带上两个计数：%s", got.Line())
	}

	// 把现场删掉 → 漂移条数必须涨上去（以现场为准）。
	if err := os.RemoveAll(filepath.Join(root, "versions")); err != nil {
		t.Fatal(err)
	}
	got = PreflightHome(root)
	if !got.DriftKnown || got.Drift == 0 {
		t.Fatalf("盘上没东西了却没判出漂移：%+v", got)
	}
	if !strings.Contains(got.Line(), "安装异常") {
		t.Errorf("漂移话术不对：%s", got.Line())
	}

	// 账被写坏 → 只能说"读不出来"，不许演成"没装过"或"账实相符"。
	if err := os.WriteFile(ledger.OwnLedgerPath(root), []byte("{坏掉的 json"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = PreflightHome(root)
	if got.LedgerKnown {
		t.Fatal("坏账被当成读成功了")
	}
	line := got.Line()
	if !strings.Contains(line, "无法读取") || !strings.Contains(line, "无法确认安装状态") {
		t.Errorf("坏账的预检话术不对：%s", line)
	}
	for _, forbidden := range []string{"安装异常 0 条", "0 项软件"} {
		if strings.Contains(line, forbidden) {
			t.Errorf("预检把读不出来演成了 %q：%s", forbidden, line)
		}
	}
}

// 判据 8：通知开关走真实点击，改完落盘（默认必须是关）。
func TestNotifySwitchPersists(t *testing.T) {
	root := t.TempDir()
	p := NewSettings(root)
	if p.Prefs.Notify {
		t.Fatal("通知默认就该是关（未经机主同意不弹系统通知）")
	}
	d := openSettings(t, p)
	n, ok := nodeWith(t, d, gfx.RoleSwitch, "")
	if !ok {
		t.Fatalf("屏面上没有通知开关：\n%s", screenText(t, d))
	}
	if n.Checked {
		t.Error("无障碍树说通知是开着的，默认该是关")
	}
	clickNode(t, d, gfx.RoleSwitch, "")
	if !p.Prefs.Notify {
		t.Error("点了开关却没打开通知")
	}
	back, err := ledger.ReadPrefs(root)
	if err != nil {
		t.Fatal(err)
	}
	if !back.Notify {
		t.Error("通知开关没落盘")
	}
	if !strings.Contains(screenText(t, d), "已开启系统通知") {
		t.Errorf("开关状态没在屏面上说明：\n%s", screenText(t, d))
	}
	// 再点回去（两态都要能走）。
	clickNode(t, d, gfx.RoleSwitch, "")
	if p.Prefs.Notify {
		t.Error("关不掉通知")
	}
	if back, err := ledger.ReadPrefs(root); err != nil || back.Notify {
		t.Errorf("关掉没落盘：%+v %v", back, err)
	}
}

// 判据 9：偏好文件坏了必须**明写在屏面上**，不许悄悄按默认值演（红线 A2）。
func TestCorruptPrefsShownOnScreen(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(ledger.PrefsPath(root)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ledger.PrefsPath(root), []byte("{这不是 json"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := NewSettings(root)
	if p.PrefsErr == "" {
		t.Fatal("坏偏好被静默吞了（读回来当没问题）")
	}
	d := openSettings(t, p)
	text := screenText(t, d)
	if !strings.Contains(text, "无法读取偏好设置") {
		t.Errorf("屏面没写偏好读不出来：\n%s", text)
	}
	if !strings.Contains(text, "默认设置") {
		t.Errorf("没说明现在画的是默认值（机主会以为自己的选择还在）：\n%s", text)
	}
	// 屏面仍可用：照样有一段选中态，不画成"谁都没选"。
	clickNode(t, d, gfx.RoleButton, "外观主题")
	var selected int
	for _, label := range []string{"浅色", "深色", "跟随系统"} {
		if n, ok := nodeWith(t, d, gfx.RoleTab, label); ok && n.Selected {
			selected++
		}
	}
	if selected != 1 {
		t.Errorf("偏好坏了以后配色选中态是 %d 段，该恰好一段", selected)
	}
}

// 判据 10：版本号来自注入；数据根经测量后在目录树根行上屏，界面不许自己编。
func TestVersionAndRootShown(t *testing.T) {
	root := t.TempDir()
	p := NewSettings(root)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p.storageLoaded = true
	p.report = measureStorage(ctx, root)
	p.usage = nil
	d := openSettings(t, p)
	clickNode(t, d, gfx.RoleButton, "关于与更新")
	text := screenText(t, d)
	if !strings.Contains(text, "版本：未知") {
		t.Errorf("没传版本号时该明写未登记：\n%s", text)
	}
	if strings.Contains(text, "Copyright") {
		t.Errorf("没注入版权署名，屏面不许自己编：\n%s", text)
	}
	clickNode(t, d, gfx.RoleButton, "存储目录")
	text = screenText(t, d)
	if !strings.Contains(text, root) {
		t.Errorf("数据根没上屏（传了 Home 就该显示它）：\n%s", text)
	}

	p.Version = "0.1.0"
	p.Copyright = "Copyright © 2026 hanxi · 归墟（guixu）"
	p.Repo = "https://github.com/han-xi-ya/guixu"
	d = openSettings(t, p)
	clickNode(t, d, gfx.RoleButton, "关于与更新")
	if !strings.Contains(screenText(t, d), "版本 0.1.0") {
		t.Errorf("版本号没上屏：\n%s", screenText(t, d))
	}
	if !strings.Contains(screenText(t, d), "Copyright © 2026 hanxi") {
		t.Errorf("版权署名没上屏：\n%s", screenText(t, d))
	}
	if !strings.Contains(screenText(t, d), "仓库：https://github.com/han-xi-ya/guixu") {
		t.Errorf("仓库地址没上屏：\n%s", screenText(t, d))
	}

	// 没传 Home 时回落到 dataroot.Root()（口径只在 dataroot 一处，界面不许再算一遍）。
	q := &SettingsPanel{}
	if q.Root() != dataroot.Root() {
		t.Errorf("空 Home 没回落到 dataroot.Root()：%q", q.Root())
	}
}

// 关于页：仓库行可打开可复制；检查更新走后台，点下先画"正在检查"，
// 结果经通道回流——界面线程绝不替网络等（窗口不许假死）。
func TestAboutRepoAndAsyncUpdate(t *testing.T) {
	root := t.TempDir()
	p := NewSettings(root)
	p.Version = "0.1.0"
	p.Repo = "https://github.com/han-xi-ya/guixu"
	var opened string
	p.OnOpenRepo = func(url string) error { opened = url; return nil }
	gate := make(chan struct{})
	p.OnCheckUpdate = func() (UpdateOutcome, string) {
		<-gate
		return UpdateAvailable, "最新 v9.9.9（当前 0.1.0）"
	}
	d := openSettings(t, p)
	clickNode(t, d, gfx.RoleButton, "关于与更新")
	text := screenText(t, d)
	if !strings.Contains(text, "仓库：https://github.com/han-xi-ya/guixu") {
		t.Fatalf("仓库地址没上屏：\n%s", text)
	}
	clickNode(t, d, gfx.RoleButton, "打开")
	if opened != p.Repo {
		t.Errorf("点打开没把地址递给回调：%q", opened)
	}
	if !strings.Contains(screenText(t, d), "已在系统浏览器打开") {
		t.Errorf("打开结果没回话：\n%s", screenText(t, d))
	}
	clickNode(t, d, gfx.RoleButton, "检查更新")
	if !strings.Contains(screenText(t, d), "正在检查发布源") {
		t.Errorf("后台在跑时屏面该说正在检查：\n%s", screenText(t, d))
	}
	close(gate)
	text = waitText(t, d, "有可用更新")
	if !strings.Contains(text, "最新 v9.9.9") {
		t.Errorf("详情没上屏：\n%s", text)
	}
}

// 强杀确认开关：默认必须是"问"，关掉要落进 AskBeforeKill 名单并落盘，再点回来也要落盘。
func TestKillGuardSwitchPersists(t *testing.T) {
	root := t.TempDir()
	p := NewSettings(root)
	if !p.Prefs.AsksBeforeKill(spec.FeaturePortKill) {
		t.Fatal("默认就该在强杀前确认（安全的一侧）")
	}
	d := openSettings(t, p)
	clickNode(t, d, gfx.RoleButton, "常规偏好")
	sw, ok := nodeWith(t, d, gfx.RoleSwitch, "结束端口占用进程前先确认")
	if !ok {
		t.Fatalf("常规偏好页没有强杀确认开关：\n%s", screenText(t, d))
	}
	if !sw.Checked {
		t.Error("无障碍树说强杀确认是关着的，默认该是开")
	}
	clickNode(t, d, gfx.RoleSwitch, "结束端口占用进程前先确认")
	if p.Prefs.AsksBeforeKill(spec.FeaturePortKill) {
		t.Error("点了开关却没改成不再询问")
	}
	back, err := ledger.ReadPrefs(root)
	if err != nil {
		t.Fatal(err)
	}
	if back.AsksBeforeKill(spec.FeaturePortKill) {
		t.Error("不再询问名单没落盘")
	}
	if !strings.Contains(screenText(t, d), "直接终止") {
		t.Errorf("跳过确认的后果没在屏面上说清楚：\n%s", screenText(t, d))
	}
	clickNode(t, d, gfx.RoleSwitch, "结束端口占用进程前先确认")
	if back, err := ledger.ReadPrefs(root); err != nil || !back.AsksBeforeKill(spec.FeaturePortKill) {
		t.Errorf("恢复确认没落盘：%+v %v", back, err)
	}
}

// 关于页「更新并重启」钮：未接线不画、结论非「有可用更新」不画、
// 画了才能按；按下后逐段回显后端递来的进展、过程中禁用重复点、
// 失败停在原地报原因并明说旧版仍可用。
func TestSelfUpdateButtonFlow(t *testing.T) {
	root := t.TempDir()
	p := NewSettings(root)
	p.Version = "0.1.0"
	p.OnCheckUpdate = func() (UpdateOutcome, string) { return UpdateAvailable, "最新 v9.9.9（当前 0.1.0）" }
	d := openSettings(t, p)
	clickNode(t, d, gfx.RoleButton, "关于与更新")
	clickNode(t, d, gfx.RoleButton, "检查更新")
	waitText(t, d, "有可用更新")
	if _, ok := nodeWith(t, d, gfx.RoleButton, "更新并重启"); ok {
		t.Fatal("没接线却画了「更新并重启」")
	}
	// 接线了但结论是"已是最新"→ 还是不画（钮跟着检查结论走，不跟着接线与否走）。
	var calls atomic.Int32
	done := make(chan struct{})
	p.OnSelfUpdate = func(report func(string)) error {
		calls.Add(1)
		report("正在下载 v9.9.9（35.00 MiB）…")
		<-done
		return errors.New("验收桩：校验未过，已删除临时件")
	}
	p.SetUpdate(&UpdateResult{Outcome: UpdateUpToDate})
	if _, ok := nodeWith(t, d, gfx.RoleButton, "更新并重启"); ok {
		t.Fatal("结论不是「有可用更新」却画了钮")
	}
	// 结论翻回可更新 → 钮出现且可按。
	p.SetUpdate(&UpdateResult{Outcome: UpdateAvailable, Detail: "最新 v9.9.9（当前 0.1.0）"})
	n, ok := nodeWith(t, d, gfx.RoleButton, "更新并重启")
	if !ok {
		t.Fatalf("可更新且已接线却没画钮（现有钮：%v）", buttonLabels(t, d))
	}
	if n.Disabled {
		t.Error("空闲态的更新钮不该是禁用")
	}
	clickNode(t, d, gfx.RoleButton, "更新并重启")
	waitText(t, d, "正在下载 v9.9.9（35.00 MiB）")
	// 过程中：重复点击被挡（两条替换链同时跑会互相踩 .old）。
	if n, _ = nodeWith(t, d, gfx.RoleButton, "更新并重启"); !n.Disabled {
		t.Error("更新进行中钮该禁用")
	}
	close(done)
	text := waitText(t, d, "更新失败")
	if !strings.Contains(text, "校验未过") || !strings.Contains(text, "当前版本继续可用") {
		t.Errorf("失败话术没带上原因与去向：\n%s", text)
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("整链被跑了 %d 次，期望 1 次", got)
	}
	if n, ok = nodeWith(t, d, gfx.RoleButton, "更新并重启"); !ok || n.Disabled {
		t.Error("失败收场后钮该回到可再按（重试是机主的权利）")
	}
}
