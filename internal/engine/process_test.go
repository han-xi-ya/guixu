package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

// 启停位与唤窗位的判据。
//
// 这一组钉的都是"不许把没做到说成做到了"：
// 没在跑就说没在跑、关不掉就说关不掉、没通路就说没通路。

func seedLanding(t *testing.T, root, id, version string) string {
	t.Helper()
	s, ok := spec.Get(id)
	if !ok {
		t.Fatalf("%s 没登记 spec", id)
	}
	dir := dataroot.VersionDirIn(root, id, version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, s.Layout.Anchor), []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	led := ledger.NewOwnLedger(root)
	led.RecordInstall(id, version, ledger.TakeoverRecord{
		Files: 1, Bytes: 2, Tag: "v" + version, Asset: "a.zip", URL: "http://x/a.zip",
		ZipSHA256: strings.Repeat("a", 64), ExeSHA256: strings.Repeat("b", 64)})
	if err := led.SetActive(id, version, "测试"); err != nil {
		t.Fatal(err)
	}
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	return dir
}

// 判据：数据根的默认值只有**一处**解析。
//
// 实测撞到过：命令行两个子命令各自判"字段为空就用默认"，其中一个判错了，
// 于是 status 说"未托管"、update 说"生效 1.1.2" —— 同一台机器同一时刻两个结论。
func TestRootResolvedInOnePlace(t *testing.T) {
	if got := (LocalProcess{}).Root(); got != dataroot.Root() {
		t.Errorf("空字段应回落到默认根，实际 %q vs %q", got, dataroot.Root())
	}
	mine := t.TempDir()
	if got := (LocalProcess{OwnRoot: mine}).Root(); got != mine {
		t.Errorf("显式根被覆盖：%q，期望 %q", got, mine)
	}
	// 读账必须走同一个解析（这是那条矛盾的真正根因）
	root := t.TempDir()
	seedLanding(t, root, "airsnip", "1.1.2")
	p := LocalProcess{OwnRoot: root}
	led, err := ledger.ReadOwnLedger(p.Root())
	if err != nil {
		t.Fatal(err)
	}
	if e := led.Entries["airsnip"]; e == nil || e.ActiveVersion != "1.1.2" {
		t.Errorf("按 Root() 读不到刚落的位：%+v", e)
	}
}

// 判据：没认定生效版本时，起进程必须**拒绝并列出可起版本**，不许自动挑一个。
//
// 自动挑等于用既成事实替机主做裁定（airsnip 两家版本不同这条就还悬过）。
func TestStartRefusesWithoutActiveVersion(t *testing.T) {
	root := t.TempDir()
	dir := dataroot.VersionDirIn(root, "airsnip", "0.14.0")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "airsnip.exe"), []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	led := ledger.NewOwnLedger(root)
	led.RecordTakeover("airsnip", "0.14.0", ledger.TakeoverRecord{
		Kind: ledger.KindAdopt, FromDir: "X:\\somewhere", Files: 1, Bytes: 2})
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	err := LocalProcess{OwnRoot: root}.Start("airsnip", "")
	if err == nil {
		t.Fatal("没认定生效版本却把进程起了")
	}
	if !strings.Contains(err.Error(), "0.14.0") {
		t.Errorf("报错却没列出可起版本：%v", err)
	}
}

// 判据：账说落了位、盘上却没有主程序 ⇒ 明确拒绝，不许"起了再说"。
func TestStartRejectsMissingExe(t *testing.T) {
	root := t.TempDir()
	led := ledger.NewOwnLedger(root)
	led.RecordInstall("airsnip", "9.9.9", ledger.TakeoverRecord{
		Files: 1, Bytes: 2, ZipSHA256: strings.Repeat("a", 64), ExeSHA256: strings.Repeat("b", 64)})
	if err := led.SetActive("airsnip", "9.9.9", "测试"); err != nil {
		t.Fatal(err)
	}
	// 目录建了但里面没有 exe（装失败的典型形态）
	if err := os.MkdirAll(dataroot.VersionDirIn(root, "airsnip", "9.9.9"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	if err := (LocalProcess{OwnRoot: root}).Start("airsnip", ""); err == nil {
		t.Fatal("落位里没有主程序却报启动成功")
	}
}

// 判据：没在跑时 Stop 必须说"没在跑"，不许报"已停止"（红线 A2）。
func TestStopSaysWhenNothingRuns(t *testing.T) {
	root := t.TempDir()
	seedLanding(t, root, "airsnip", "1.1.2")
	err := LocalProcess{OwnRoot: root, GraceWait: 200 * time.Millisecond}.Stop("airsnip", true)
	if err == nil || !strings.Contains(err.Error(), "没有在跑") {
		t.Errorf("没有实例却返回成功（假话）：%v", err)
	}
}

// 判据：没声明可见窗的家，唤窗位必须**静态**说没通路 ——
// 界面据此不画那颗点了不会成事的钮（红线 A3，旧实现ccswitch 的病根）。
func TestWakeRefusesWithoutDeclaration(t *testing.T) {
	s, ok := spec.Get("airsnip")
	if !ok {
		t.Fatal("airsnip 没登记 spec")
	}
	if s.Process.WindowTitleLike != "" {
		t.Skip("这家声明了可见窗判据，本判据的前提不成立")
	}
	w := WakeSlot()
	if w.CanWake(s.ID) {
		t.Error("spec 没声明可见窗，CanWake 却为真（界面会画出假钮）")
	}
	if err := w.Wake(s.ID); !errors.Is(err, ErrWakeUnavailable) {
		t.Errorf("Wake 应报 ErrWakeUnavailable，实际: %v", err)
	}
}

// 判据：HostedPid 只在"恰好一个实例"时给号，多实例时不猜。
func TestHostedPidDoesNotGuess(t *testing.T) {
	root := t.TempDir()
	seedLanding(t, root, "airsnip", "1.1.2")
	pid, n := LocalProcess{OwnRoot: root}.HostedPid("airsnip")
	if pid != 0 || n != 0 {
		t.Errorf("没有实例在场时应返回 (0,0)，实际 (%d,%d)", pid, n)
	}
	// 没登记 spec 的家也不该 panic
	if pid, n := (LocalProcess{OwnRoot: root}).HostedPid("没有这家"); pid != 0 || n != 0 {
		t.Errorf("未知家应返回 (0,0)，实际 (%d,%d)", pid, n)
	}
}

// 判据：无驻留形态（spec.Process.Headless）的 Start 必须**直接拒绝并说明原因**，
// 不许空跑一次"起不来"——它的 exe 跑完即退，"启动"这个概念对它不成立。
func TestStartRefusesHeadless(t *testing.T) {
	s, ok := spec.Get("sculta")
	if !ok || !s.Process.Headless {
		t.Fatal("sculta 应登记为无驻留形态")
	}
	root := t.TempDir()
	seedLanding(t, root, "sculta", "0.4.7") // 落位与生效版本都齐——唯独形态不允许起
	err := LocalProcess{OwnRoot: root}.Start("sculta", "")
	if err == nil {
		t.Fatal("无驻留形态却把 Start 放行了")
	}
	if !strings.Contains(err.Error(), "无驻留") {
		t.Errorf("报错要说明形态原因：%v", err)
	}
}
