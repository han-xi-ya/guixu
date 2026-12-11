package ledger

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"guixu/internal/dataroot"
)

// 归墟自己的账必须**能读回来、写坏了能报、不留半枚**。
//
// 这条为什么值得单独测：旧实现现场的账本正是坏在这些地方 ——
// 旧实现侧有 `memo.json.migrated` 迁移残骸，旧实现侧有 `shortcuts.json` 记着
// 一个已经不存在的 .lnk。归墟以后是唯一事实源，它自己不能留同类病。

func TestOwnLedgerRoundTrip(t *testing.T) {
	root := t.TempDir()
	led := NewOwnLedger(root)
	led.RecordTakeover("x", "1.0.0", TakeoverRecord{FromDir: `E:\src`, Files: 3, Bytes: 99, At: "2026-12-08T19:00:00+08:00"})
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	back, err := ReadOwnLedger(root)
	if err != nil {
		t.Fatal(err)
	}
	e := back.Entries["x"]
	if e == nil || len(e.Versions) != 1 || e.Versions[0] != "1.0.0" {
		t.Fatalf("读回来不对：%+v", e)
	}
	rec := e.Takeovers["1.0.0"]
	if rec.FromDir != `E:\src` || rec.Files != 3 || rec.Bytes != 99 {
		t.Errorf("凭据丢了：%+v", rec)
	}
	if back.Schema != OwnLedgerSchema || back.Root != root {
		t.Errorf("账本头不对：schema=%d root=%s", back.Schema, back.Root)
	}
}

// 没有账 = 空账 + 无错误（"还没接管过"是合法状态，不是故障）。
func TestReadOwnLedgerAbsentIsEmpty(t *testing.T) {
	led, err := ReadOwnLedger(filepath.Join(t.TempDir(), "不存在"))
	if err != nil {
		t.Fatalf("账本不存在不该报错：%v", err)
	}
	if len(led.Entries) != 0 {
		t.Errorf("空账却有 %d 条", len(led.Entries))
	}
}

// 账本被写坏（不是合法 json / 结构版本对不上）必须**报错**，不许当空账。
//
// 把坏账当空账 = 把"我不知道"演成"什么都没装"（红线 A2 同族）。
func TestReadOwnLedgerRejectsCorrupt(t *testing.T) {
	root := t.TempDir()
	path := OwnLedgerPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{ 这不是 json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadOwnLedger(root); err == nil {
		t.Fatal("坏账被静默当成了空账")
	}
	if err := os.WriteFile(path, []byte(`{"schema":99,"root":"x","entries":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := ReadOwnLedger(root)
	if err == nil || !strings.Contains(err.Error(), "结构版本") {
		t.Fatalf("结构版本对不上必须报错并说明，实际: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"schema":1,"entries":{"broken":null}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := DriftOwn(root); err == nil || !strings.Contains(err.Error(), "broken") {
		t.Fatalf("无法对账的条目必须带名报错：%v", err)
	}
}

// 写账不许留下半枚：临时文件在成功之后必须不存在。
func TestOwnLedgerWriteLeavesNoTemp(t *testing.T) {
	root := t.TempDir()
	led := NewOwnLedger(root)
	led.RecordTakeover("x", "1.0.0", TakeoverRecord{})
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(OwnLedgerPath(root) + ".writing"); !os.IsNotExist(err) {
		t.Error("写成功后还留着 .writing 临时文件（红线 B2 中间态）")
	}
}

// 同一版本重复接管只该留一条记录，不该把清单撑长。
func TestRecordTakeoverIdempotent(t *testing.T) {
	led := NewOwnLedger("r")
	led.RecordTakeover("x", "1.0.0", TakeoverRecord{Files: 1})
	led.RecordTakeover("x", "1.0.0", TakeoverRecord{Files: 2})
	e := led.Entries["x"]
	if len(e.Versions) != 1 {
		t.Errorf("版本清单被重复登记撑成 %v", e.Versions)
	}
	if e.Takeovers["1.0.0"].Files != 2 {
		t.Errorf("凭据没更新：%+v", e.Takeovers["1.0.0"])
	}
}

// 生效版本必须是已接管的版本 —— 否则就是"账说生效、盘上没有"（红线 B5）。
func TestSetActiveRejectsUnadopted(t *testing.T) {
	led := NewOwnLedger("r")
	led.RecordTakeover("x", "1.0.0", TakeoverRecord{})
	if err := led.SetActive("x", "2.0.0", "没接管过"); err == nil {
		t.Fatal("未接管的版本被认定为生效了")
	}
	if err := led.SetActive("x", "1.0.0", "机主裁定"); err != nil {
		t.Fatal(err)
	}
	if led.Entries["x"].ActiveVersion != "1.0.0" {
		t.Errorf("生效版本没写进去")
	}
}

// 账与现场对不上时，DriftOwn 必须点名到具体是哪一家哪一版。
func TestDriftOwnNamesTheEntry(t *testing.T) {
	root := t.TempDir()
	led := NewOwnLedger(root)
	led.RecordTakeover("x", "1.0.0", TakeoverRecord{})
	// 补一个空目录：InstalledHere 只看目录在不在，"目录在但是空的"由
	// internal/gates 的 own-layout 判据负责卡（那边要求锚点存在）。
	// 这里要验的是"账实相符"这一维，不是"落位是否完整"那一维 —— 分开。
	if err := os.MkdirAll(dataroot.VersionDirIn(root, "x", "1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := led.SetActive("x", "1.0.0", "测试"); err != nil {
		t.Fatal(err)
	}
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	drift, err := DriftOwn(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(drift) != 0 {
		t.Fatalf("账与现场一致时不该有漂移：%v", drift)
	}
	// 再把目录删掉：漂移必须立刻出现，并且**点名到具体哪一家哪一版**。
	if err := os.RemoveAll(dataroot.VersionDirIn(root, "x", "1.0.0")); err != nil {
		t.Fatal(err)
	}
	drift, err = DriftOwn(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(drift) != 2 { // 版本不在盘上 + 生效版本不在盘上
		t.Fatalf("漂移条数=%d，期望 2：%v", len(drift), drift)
	}
	joined := strings.Join(drift, "\n")
	if !strings.Contains(joined, "x 1.0.0") || !strings.Contains(joined, "生效版本") {
		t.Errorf("漂移没说清是哪一家哪一版：%s", joined)
	}
}
