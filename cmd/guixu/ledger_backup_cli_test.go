package main

import (
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/ledger"
)

// TestLedgerBackupCLI 端到端卡住防丢链路：导出 → 清账 → 预览不写 → --apply 写回。
func TestLedgerBackupCLI(t *testing.T) {
	root := t.TempDir()
	led := ledger.NewOwnLedger(root)
	led.RecordInstall("frpc", "0.72.0", ledger.TakeoverRecord{
		ZipSHA256: "ab12", ExeSHA256: "cd34", Files: 2, Bytes: 8,
		At: "2026-12-01T00:00:00+08:00",
	})
	if err := led.SetActive("frpc", "0.72.0", "cli 测试认定"); err != nil {
		t.Fatal(err)
	}
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	bak := filepath.Join(t.TempDir(), "bk.json")

	// 参数闸：--out 缺、未知选项都要报错。
	if err := runExportLedger([]string{"--root", root}); err == nil {
		t.Error("export-ledger 缺 --out 应报错")
	}
	if err := runExportLedger([]string{"--root", root, "--nope"}); err == nil {
		t.Error("export-ledger 未知选项应报错")
	}
	if err := runExportLedger([]string{"--root", root, "--out", bak, "--quiet"}); err != nil {
		t.Fatalf("导出失败: %v", err)
	}
	if _, err := os.Stat(bak); err != nil {
		t.Fatalf("快照没落盘: %v", err)
	}

	// 账丢了。
	if err := os.Remove(ledger.OwnLedgerPath(root)); err != nil {
		t.Fatal(err)
	}

	// 参数闸：--in 缺、损坏、--dry-run 与 --apply 互斥。
	if err := runImportLedger([]string{"--root", root}); err == nil {
		t.Error("import-ledger 缺 --in 应报错")
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte(`{oops`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runImportLedger([]string{"--root", root, "--in", bad}); err == nil {
		t.Error("损坏快照应拒读报错，不许折成空账")
	}
	if err := runImportLedger([]string{"--root", root, "--in", bak, "--dry-run", "--apply"}); err == nil {
		t.Error("--dry-run 与 --apply 应互斥")
	}

	// 默认只预览，不写盘。
	if err := runImportLedger([]string{"--root", root, "--in", bak, "--dry-run"}); err != nil {
		t.Fatalf("预览失败: %v", err)
	}
	if _, err := os.Stat(ledger.OwnLedgerPath(root)); !os.IsNotExist(err) {
		t.Fatal("dry-run 不该写账本")
	}

	// --apply 才落盘，且回读一致。
	if err := runImportLedger([]string{"--root", root, "--in", bak, "--apply"}); err != nil {
		t.Fatalf("导入失败: %v", err)
	}
	got, err := ledger.ReadOwnLedger(root)
	if err != nil {
		t.Fatal(err)
	}
	e := got.Entries["frpc"]
	if e == nil || e.ActiveVersion != "0.72.0" || e.KindOf("0.72.0") != ledger.KindFetch {
		t.Fatalf("导入回读的账不对: %+v", e)
	}
	if rec := e.Takeovers["0.72.0"]; rec.ZipSHA256 != "ab12" || rec.ExeSHA256 != "cd34" {
		t.Errorf("来源摘要在导入后丢失: %+v", rec)
	}

	// 再导一次：账已一致，NothingToDo，不许写出任何噪音改动。
	before, err := os.ReadFile(ledger.OwnLedgerPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if err := runImportLedger([]string{"--root", root, "--in", bak, "--apply"}); err != nil {
		t.Fatalf("重复导入失败: %v", err)
	}
	after, err := os.ReadFile(ledger.OwnLedgerPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Error("账已一致时重复 --apply 不该改写账本")
	}
}
