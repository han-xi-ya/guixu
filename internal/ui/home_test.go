package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

// 屏面判据：**不真开窗口也能驱动窗口**（viva 自带的形式）。
//
// 这条判据的价值：屏面改动**先过离线判据**，再上真机
// （旧实现吃过"1,585 条判据全绿、屏面一次没在真机看过"的亏，红线 A8）。
//
// # 数据源换了（机主裁定"旧实现消失"之后）
//
// 屏面只读**归墟自己的账**（`<root>/state/guixu.json`）+ spec 目录。
// 所以判据一律用 `isolateRoot` 把数据根指到临时目录，
// 绝不再碰真机上的旧数据根 —— 那正是被判据 legacy-free-runtime 禁掉的东西。

// isolateRoot 把归墟的数据根挪到临时目录（APPDATA 兜底口径见 dataroot）。
func isolateRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	t.Setenv("GUIXU_DATA_ROOT", filepath.Join(root, "guixu"))
	// 便携优先会盖过 APPDATA：确保可执行文件同盘没有 guixu\ 目录参与判定。
	if got := dataroot.Root(); !strings.HasPrefix(got, filepath.Clean(root)) {
		t.Skipf("本机处于便携模式（数据根 %s），临时根挪不动，跳过", got)
	}
	return filepath.Join(root, "guixu")
}

// seed 在自己的账里落一家并造出对应现场（以现场为准，光写账会被判漂移）。
func seed(t *testing.T, root, id, version, kind string, withDigest bool) {
	t.Helper()
	dir := dataroot.VersionDirIn(root, id, version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s, ok := spec.Get(id)
	if !ok {
		t.Fatalf("%s 没登记 spec", id)
	}
	if err := os.WriteFile(filepath.Join(dir, s.Layout.Anchor), []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	led := ledger.NewOwnLedger(root)
	rec := ledger.TakeoverRecord{Kind: kind, Files: 1, Bytes: 2}
	if kind == ledger.KindFetch {
		rec.Tag = "v" + version
		rec.Asset = "x.zip"
		rec.URL = "http://example.invalid/x.zip"
		if withDigest {
			rec.ZipSHA256 = strings.Repeat("a", 64)
			rec.ExeSHA256 = strings.Repeat("b", 64)
		}
	} else {
		rec.FromDir = `X:\旧根\versions\` + id + "_" + version
	}
	led.RecordTakeover(id, version, rec)
	if err := led.SetActive(id, version, "测试认定"); err != nil {
		t.Fatal(err)
	}
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
}

// open 建一个不真开窗口的驱动。
func open(t *testing.T, m *Model) *app.Driver {
	t.Helper()
	return workbenchDriver(t, func(c ui.C) {
		m.Page(c, func(id string) { t.Fatalf("意外导航到 %s", id) })
	})
}

func workbenchDriver(t *testing.T, view func(ui.C)) *app.Driver {
	t.Helper()
	page := ui.NewPage(ui.PageConfig{View: view})
	driver, err := app.NewDriver(ui.Configure(page, config()), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return driver
}

// config 是主窗口配置（抽出来，测试与真跑共用一份）。
func config() app.Config {
	return app.Config{Title: "归墟 guixu", Width: 1080, Height: 680}
}

// screenText 取屏面上的全部文字（判据据此验内容，不看返回值）。
func screenText(t *testing.T, d *app.Driver) string {
	t.Helper()
	var b strings.Builder
	for _, l := range d.Snapshot().Labels {
		b.WriteString(l.Value)
		b.WriteString("\n")
	}
	return b.String()
}

func buttons(t *testing.T, d *app.Driver) []string {
	t.Helper()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range d.Accessibility() {
		if n.Role == gfx.RoleButton {
			out = append(out, n.Label)
		}
	}
	return out
}

// selectAndPaint 选中一行并刷新一帧（屏面判据的统一入口）。
func selectAndPaint(t *testing.T, m *Model, row int) *app.Driver {
	t.Helper()
	d := workbenchDriver(t, m.Hosted)
	m.table.Select(row)
	m.hostedTab = managedVersions
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	return d
}

// 判据 1：屏面不是空白。
func TestScreenShowsSomething(t *testing.T) {
	isolateRoot(t)
	m := NewModel()
	d := open(t, m)
	if strings.TrimSpace(screenText(t, d)) == "" {
		t.Fatal("屏面是空的 —— 页没有画出任何东西")
	}
}

// 判据 2：还没落位任何一家时，界面必须**明说**，不许演成"什么都没有"的空白。
func TestEmptyHomeSaysSo(t *testing.T) {
	isolateRoot(t)
	m := NewModel()
	if m.err != "" {
		t.Fatalf("没账不该算读失败：%s", m.err)
	}
	m.moduleCatalogSelected = false // 家底与列表在软件管理页
	d := open(t, m)
	text := screenText(t, d)
	if !strings.Contains(text, "已托管 (0)") {
		t.Errorf("屏面没如实说一家都没托管：%s", text)
	}
	// 登记过但没装的家仍要列出来（那是待办，不该被藏掉）
	if !strings.Contains(text, "未托管") {
		t.Errorf("已登记未安装的家没出现在表里：%s", text)
	}
}

// 判据 3：落位一家后，状态、生效版本、落位路径、凭据都要出现在屏面上。
func TestHostedRowShowsDetail(t *testing.T) {
	root := isolateRoot(t)
	s, ok := spec.Get("airsnip")
	if !ok {
		t.Fatal("airsnip 没登记 spec")
	}
	seed(t, root, s.ID, "1.1.2", ledger.KindFetch, true)

	m := NewModel()
	m.moduleCatalogSelected = false // 筛选钮与计数在软件管理页
	if m.err != "" {
		t.Fatal(m.err)
	}
	if len(m.rowIDs) == 0 || m.rowIDs[0] != s.ID {
		t.Fatalf("已托管软件没有排在首行：%v", m.rowIDs)
	}
	if m.rows[0][1] != "已托管" || m.rows[0][2] != "1.1.2" {
		t.Errorf("行内容不对：%v", m.rows[0])
	}
	d := selectAndPaint(t, m, 0)
	text := screenText(t, d)
	if !strings.Contains(screenText(t, open(t, m)), "已托管 (1)") {
		t.Errorf("汇总没算上托管的家：%s", text)
	}
	if !strings.Contains(text, "上游安装包") {
		t.Errorf("详情没说是自己装的（来源要一眼看得出）：%s", text)
	}
	if !strings.Contains(text, dataroot.VersionDirIn(root, s.ID, "1.1.2")) {
		t.Errorf("详情没画落位路径：%s", text)
	}
	if !strings.Contains(text, "安装记录与本地文件一致") {
		t.Errorf("账实相符时也该明说（不说等于没判）：%s", text)
	}
}

// 判据 4：**缺官方摘要**的落位要在界面上看得见（红线 A2：不许演成正常）。
func TestMissingDigestVisible(t *testing.T) {
	root := isolateRoot(t)
	seed(t, root, "airsnip", "1.0.0", ledger.KindFetch, false)
	m := NewModel()
	text := screenText(t, selectAndPaint(t, m, 0))
	if !strings.Contains(text, "缺摘要") {
		t.Errorf("自己装的却没摘要，界面没标出来：%s", text)
	}
}

// 判据 5：账与现场对不上时，界面必须逐条列出漂移（红线 B5：以现场为准）。
func TestDriftShownOnScreen(t *testing.T) {
	root := isolateRoot(t)
	seed(t, root, "airsnip", "1.1.2", ledger.KindFetch, true)
	// 把落位目录删掉：账还在，现场没了
	if err := os.RemoveAll(dataroot.VersionDirIn(root, "airsnip", "1.1.2")); err != nil {
		t.Fatal(err)
	}
	m := NewModel()
	if len(m.drift) == 0 {
		t.Fatal("漂移没算出来")
	}
	text := screenText(t, selectAndPaint(t, m, 0))
	if !strings.Contains(text, "安装异常：") {
		t.Errorf("漂移没写进界面：%s", text)
	}
	if !strings.Contains(text, "1.1.2") {
		t.Errorf("漂移没说清是哪一版：%s", text)
	}
}

// 判据 6：账本被写坏时必须报错并显示原因，**不许折成空表**（红线 A2）。
func TestCorruptLedgerShowsError(t *testing.T) {
	root := isolateRoot(t)
	if err := os.MkdirAll(filepath.Join(root, "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ledger.OwnLedgerPath(root), []byte("{ 坏 json"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewModel()
	if m.err == "" {
		t.Fatal("坏账被判成读成功")
	}
	text := screenText(t, open(t, m))
	if !strings.Contains(text, "无法读取安装记录") {
		t.Errorf("失败原因没上屏：%s", text)
	}
}

// 判据 7：spec 登记的家，中文名从数据来（界面不许硬编码）。
func TestTableShowsSpecName(t *testing.T) {
	isolateRoot(t)
	m := NewModel()
	s, _ := spec.Get("airsnip")
	found := false
	for _, r := range m.rows {
		if r[0] == s.NameCN {
			found = true
		}
	}
	if !found {
		t.Errorf("表里没有 spec 里的中文名 %q：%v", s.NameCN, m.rows)
	}
}

// 判据 8：**没有执行器就不画按钮**（红线 A3：不许留点了不会成事的假钮）。
func TestSelectedRowShowsActionButtons(t *testing.T) {
	root := isolateRoot(t)
	seed(t, root, "airsnip", "1.1.2", ledger.KindFetch, true)
	s, _ := spec.Get("airsnip")

	m := NewModel()
	m.Select(s.ID)
	d := workbenchDriver(t, m.Hosted)
	without := buttons(t, d)
	m.SetActionRunner(func(id, verb string) (bool, string) { return true, "测试送达" })
	with := buttons(t, d)
	for _, a := range s.Actions {
		for _, label := range without {
			if label == a.Label {
				t.Errorf("未接入执行器仍显示动作 %q", label)
			}
		}
		count := 0
		for _, label := range with {
			if label == a.Label {
				count++
			}
		}
		if count != 1 {
			t.Errorf("应显示一个 %q 动作按钮，实际 %d 个", a.Label, count)
		}
	}
}

// 判据 10：没登记 spec 却在账里有落位 —— 界面上必须标出来（孤儿落位）。
func TestOrphanHostingVisible(t *testing.T) {
	root := isolateRoot(t)
	led := ledger.NewOwnLedger(root)
	led.RecordTakeover("ghostid", "1.0.0", ledger.TakeoverRecord{
		Kind: ledger.KindAdopt, FromDir: "X:\\somewhere", Files: 1, Bytes: 2})
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	m := NewModel()
	found := false
	for _, r := range m.rows {
		if strings.Contains(r[0], "ghostid") && strings.Contains(strings.Join(r, " "), "未登记的软件") {
			found = true
		}
	}
	if !found {
		t.Errorf("账里有个没登记 spec 的落位，界面没认领它：%v", m.rows)
	}
}

func TestWorkbenchSearchAndOpenHosted(t *testing.T) {
	root := isolateRoot(t)
	s, _ := spec.Get("papertodo")
	seed(t, root, s.ID, "3.40", ledger.KindFetch, true)
	m, shell := NewModel(), NewShell()
	m.moduleCatalogSelected = false // 本测走软件管理面（默认页是模块目录）
	d := workbenchDriver(t, func(c ui.C) {
		if shell.Current() == PageHosted {
			m.Select(shell.Selected())
			m.Hosted(c)
			return
		}
		m.Page(c, func(id string) { shell.Select(id, PageHosted) })
	})
	click := func(role gfx.Role, label string) {
		t.Helper()
		for _, n := range d.Accessibility() {
			if n.Role == role && n.Label == label {
				if err := d.Click(n.Bounds.X+n.Bounds.Width/2, n.Bounds.Y+n.Bounds.Height/2); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatalf("找不到 %q：%v", label, d.Accessibility())
	}
	typeText := func(value string) {
		t.Helper()
		click(gfx.RoleTextField, "全局搜索")
		if err := d.Type(value); err != nil {
			t.Fatal(err)
		}
		if err := d.Paint(); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Resize(640, 680); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(screenText(t, d), "最近使用") {
		t.Fatal("窄屏没有打开记录时不应占用目录空间")
	}
	typeText("NoMatch-98431")
	if !strings.Contains(screenText(t, d), "没有匹配「NoMatch-98431」的软件") {
		t.Fatal("无匹配时没有回显原始检索词")
	}
	click(gfx.RoleButton, "清空搜索")
	typeText("便签")
	text := screenText(t, d)
	if !strings.Contains(text, s.NameCN) || !strings.Contains(text, "切换版本不会自动迁移") ||
		strings.Contains(text, "上游安装包") || strings.Contains(text, "未托管") {
		t.Fatalf("检索结果错误或工作台混入详情：%s", text)
	}
	click(gfx.RoleButton, "清空搜索")
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if m.workbenchQuery != "" {
		t.Fatal("有匹配时清空搜索没有复位")
	}
	typeText("PAPERTODO")
	click(gfx.RoleButton, "打开"+s.NameCN)
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if m.SelectedID() != s.ID || !strings.Contains(screenText(t, d), "所选版本：3.40") {
		t.Fatalf("点击没有进入所选软件的托管页：%s", screenText(t, d))
	}
	frame := visualFrame(t, d)
	visualHit(t, frame, gfx.RoleButton, "版本管理")
	shell.GoTo(PageHome)
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	click(gfx.RoleButton, s.NameCN)
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if shell.Current() != PageHosted || shell.Selected() != s.ID {
		t.Fatal("最近使用没有打开原软件")
	}
}
