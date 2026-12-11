package ledger

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// 偏好文件必须**读得回来、写坏了能报、写完不留半枚**。
//
// 与 own_test.go 对账本的三条要求同族：偏好是机主点出来的决定，
// 把它读丢了 = 界面显示的档位与他选的不一回事；
// 把坏文件当"没写过" = 偷偷把机主的选择改回默认（红线 A2）。

// 没写过偏好 = 默认值 + 无错误（"还没改过设置"是合法状态，不是故障）。
func TestReadPrefsAbsentIsDefault(t *testing.T) {
	root := filepath.Join(t.TempDir(), "还没建过的根")
	p, err := ReadPrefs(root)
	if err != nil {
		t.Fatalf("偏好不存在不该报错：%v", err)
	}
	if p == nil {
		t.Fatal("没报错却没给偏好")
	}
	if p.Theme != DefaultTheme || p.Notify != DefaultNotify {
		t.Errorf("默认值不对：theme=%q notify=%v", p.Theme, p.Notify)
	}
	if len(p.NavOpenGroups) != 0 || len(p.AskBeforeKill) != 0 {
		t.Errorf("默认不该有名单：%+v", p)
	}
	if p.Schema != PrefsSchema {
		t.Errorf("默认值的结构版本没填：%d", p.Schema)
	}
	// 默认档必须是三档之一（否则界面画不出选中态）。
	if NormalizeTheme(p.Theme) != p.Theme {
		t.Errorf("默认档位不在三档之内：%q", p.Theme)
	}
}

// 坏 json 必须**报错**，不许当空/当默认（把"读不懂"演成"机主选的是默认"是谎）。
func TestReadPrefsRejectsCorrupt(t *testing.T) {
	root := t.TempDir()
	path := PrefsPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"{", "这不是 json", `{"theme":`, `{"theme":true}`} {
		if err := os.WriteFile(path, []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadPrefs(root); err == nil {
			t.Errorf("坏内容 %q 居然读成功了", bad)
		} else if !strings.Contains(err.Error(), "解析失败") {
			t.Errorf("错误没说明白：%v", err)
		}
	}
}

// 结构版本对不上必须报错（拿新版本去读旧文件猜字段，猜错就是静默改机主设置）。
func TestReadPrefsRejectsUnknownSchema(t *testing.T) {
	root := t.TempDir()
	path := PrefsPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"schema":99,"theme":"dark","notify":true}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPrefs(root); err == nil {
		t.Fatal("陌生结构版本读成功了 —— 谁都没核对字段")
	}
	// schema 缺省（0）= 早期手写文件，按当前版本解释，不该报错。
	if err := os.WriteFile(path, []byte(`{"theme":"light"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := ReadPrefs(root)
	if err != nil {
		t.Fatalf("没有 schema 字段的偏好被判坏了：%v", err)
	}
	if p.Theme != ThemeLight || p.Schema != PrefsSchema {
		t.Errorf("读回来的不对：%+v", p)
	}
}

// 认不出的档位值折回默认档（不是报错）：文件是好的，只是那一个值我看不懂，
// 界面必须仍有一段是选中态，不能画成"谁都没选"。
func TestReadPrefsNormalizesUnknownTheme(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(PrefsPath(root)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(PrefsPath(root), []byte(`{"theme":"霓虹紫"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := ReadPrefs(root)
	if err != nil {
		t.Fatal(err)
	}
	if p.Theme != DefaultTheme {
		t.Errorf("认不出的档位没折回默认：%q", p.Theme)
	}
}

// 写完读回必须一模一样，且**不留临时文件**。
func TestPrefsRoundTripLeavesNoResidue(t *testing.T) {
	root := t.TempDir()
	p := DefaultPrefs()
	p.Theme = ThemeDark
	p.Notify = true
	p.NavOpenGroups = []string{"网络与传输", "输入与截屏"}
	p.AskBeforeKill = []string{"some-id"}
	if err := p.Write(root); err != nil {
		t.Fatal(err)
	}

	// 残骸检查：state 目录里只该有 prefs.json 这一枚文件。
	entries, err := os.ReadDir(filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if len(names) != 1 || names[0] != "prefs.json" {
		t.Fatalf("state 目录留了残骸：%v", names)
	}

	back, err := ReadPrefs(root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("写过去与读回来不一致：\n wrote %+v\n read  %+v", p, back)
	}
}

// 第二次写必须**覆盖**而不是追加/留旧文件（改名原子，读到的永远是完整一枚）。
func TestPrefsRewriteOverwrites(t *testing.T) {
	root := t.TempDir()
	first := DefaultPrefs()
	first.Theme = ThemeLight
	if err := first.Write(root); err != nil {
		t.Fatal(err)
	}
	second := DefaultPrefs()
	second.Notify = true
	if err := second.Write(root); err != nil {
		t.Fatal(err)
	}
	back, err := ReadPrefs(root)
	if err != nil {
		t.Fatal(err)
	}
	if back.Theme != DefaultTheme || !back.Notify {
		t.Errorf("覆盖没生效：%+v", back)
	}
}

// 写不存在的根要能把 state 目录建出来（设置页第一次保存就走这条路）。
func TestPrefsWriteCreatesDir(t *testing.T) {
	root := filepath.Join(t.TempDir(), "新根")
	if err := DefaultPrefs().Write(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(PrefsPath(root)); err != nil {
		t.Fatalf("写完却没有偏好文件：%v", err)
	}
}

// nil 偏好不许被当成"空的默认值"静默写盘（那会抹掉机主的设置）。
func TestPrefsWriteNilErrors(t *testing.T) {
	var p *Prefs
	if err := p.Write(t.TempDir()); err == nil {
		t.Fatal("nil 偏好写盘居然成功了")
	}
}

// 名单与展开态的增删必须去重、可逆（折叠态反复点不该越写越长）。
func TestNavAndAskHelpers(t *testing.T) {
	p := DefaultPrefs()
	if p.IsNavOpen("组A") {
		t.Fatal("默认不该是展开的")
	}
	p.SetNavOpen("组A", true)
	p.SetNavOpen("组A", true) // 重复展开
	if got := len(p.NavOpenGroups); got != 1 {
		t.Errorf("重复展开写出了 %d 条", got)
	}
	if !p.IsNavOpen("组A") {
		t.Error("展开态没记住")
	}
	p.SetNavOpen("组A", false)
	if p.IsNavOpen("组A") {
		t.Error("收起没生效")
	}

	// 强杀询问：默认要问；勾了不再问才不问；恢复询问又回到要问。
	if !p.AsksBeforeKill("x") {
		t.Error("默认就该问")
	}
	p.SetAskBeforeKill("x", false)
	if p.AsksBeforeKill("x") {
		t.Error("勾了不再问却还在问")
	}
	if !p.AsksBeforeKill("y") {
		t.Error("别人家的名单命中到不相干的了")
	}
	p.SetAskBeforeKill("x", true)
	if !p.AsksBeforeKill("x") {
		t.Error("恢复询问没生效")
	}

	// nil 接收者不许崩（界面会在没偏好时照样问）。
	var nilPrefs *Prefs
	nilPrefs.SetNavOpen("组B", true)
	nilPrefs.SetAskBeforeKill("z", false)
	if !nilPrefs.AsksBeforeKill("z") {
		t.Error("nil 偏好该按『要问』解释")
	}
}

// 档位常量与话术单源：三档、顺序、中文名各一份，不许别处再拼。
func TestThemeVocabulary(t *testing.T) {
	if len(Themes) != 3 {
		t.Fatalf("配色档位数不对：%v", Themes)
	}
	want := map[string]string{ThemeLight: "浅色", ThemeDark: "深色", ThemeSystem: "跟随系统"}
	seen := map[string]bool{}
	for _, th := range Themes {
		label := ThemeLabel(th)
		if want[th] != label {
			t.Errorf("%s 的话术是 %q，期望 %q", th, label, want[th])
		}
		if seen[label] {
			t.Errorf("两档共用了一句：%s", label)
		}
		seen[label] = true
	}
	if NormalizeTheme("霓虹") != DefaultTheme {
		t.Error("认不出的档位没折回默认")
	}
}
