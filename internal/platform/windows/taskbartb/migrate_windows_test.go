//go:build windows

package taskbartb

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/ledger"
)

// TestMigrateMovesOldPlacement：老释放位的 exe/ini/log 搬进落位树，
// 老目录删除；账里记上一笔带摘要的 adopt 凭据。
func TestMigrateMovesOldPlacement(t *testing.T) {
	root := t.TempDir()
	old := OldDir(root)
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	// 老 exe 故意放坏字节：搬家以"挪文件"为准，修复交给 Extract。
	if err := os.WriteFile(filepath.Join(old, FileName), []byte("老副本"), 0o600); err != nil {
		t.Fatal(err)
	}
	iniBody := []byte{0xFF, 0xFE} // 机主调过的配置：一个字节都不能丢
	if err := os.WriteFile(filepath.Join(old, IniFileName), iniBody, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "TaskbarTB.log"), []byte("log"), 0o600); err != nil {
		t.Fatal(err)
	}

	f := &fakeOps{}
	g, err := f.manager(root).Migrate()
	if err != nil {
		t.Fatalf("搬家失败：%v", err)
	}
	if len(g.Moved) != 3 || len(g.Kept) != 0 || g.Stopped != 0 {
		t.Fatalf("搬家结果不对：%+v", g)
	}
	if _, err := os.Stat(filepath.Join(Dir(root), IniFileName)); err != nil {
		t.Fatalf("ini 没进新家：%v", err)
	}
	got, err := os.ReadFile(filepath.Join(Dir(root), IniFileName))
	if err == nil && string(got) != string(iniBody) {
		t.Fatalf("配置内容变了样：%q", got)
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("老目录没删干净：%v", err)
	}
	// 账必须记上（own-ledger-truth / install-receipt 的落账面）。
	led, err := ledger.ReadOwnLedger(root)
	if err != nil {
		t.Fatal(err)
	}
	e := led.Entries[Subdir]
	if e == nil || len(e.Versions) != 1 || e.Versions[0] != Version {
		t.Fatalf("账里没记上落位：%+v", e)
	}
	rec := e.Takeovers[Version]
	if rec.Kind != ledger.KindAdopt || rec.ExeSHA256 != EmbeddedSHA256() || rec.Files <= 0 {
		t.Fatalf("凭据不对（install-receipt 会红）：%+v", rec)
	}
	if e.ActiveVersion != Version {
		t.Fatalf("生效版本没认定：%q", e.ActiveVersion)
	}
}

// TestMigrateIdempotentAndKeepsNew：新家已有同名 ini 时留下老副本不覆盖；
// 老目录已不在时直接返回空结果。
func TestMigrateIdempotentAndKeepsNew(t *testing.T) {
	root := t.TempDir()
	m := (&fakeOps{}).manager(root)
	if g, err := m.Migrate(); err != nil || !g.Empty() {
		t.Fatalf("没老家却动了东西或报错：%+v err=%v", g, err)
	}
	// 新家先落一份出厂默认，老家同名的必须让位（不覆盖机主/软件的新配置）。
	if err := os.MkdirAll(Dir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(IniPath(root), []byte("新配置"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := OldDir(root)
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, IniFileName), []byte("老配置"), 0o600); err != nil {
		t.Fatal(err)
	}
	g, err := m.Migrate()
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Kept) != 1 || g.Kept[0] != IniFileName {
		t.Fatalf("同名文件没如实入账留下项：%+v", g)
	}
	cur, err := os.ReadFile(IniPath(root))
	if err != nil || string(cur) != "新配置" {
		t.Fatalf("新家配置被糟蹋了：%q err=%v", cur, err)
	}
	if _, err := os.Stat(filepath.Join(old, IniFileName)); err != nil {
		t.Fatalf("留下的老副本不该被删：%v", err)
	}
}

// TestMigrateStopsOldAndRestartsNew：老路径实例先停、按新路径原样拉起。
func TestMigrateStopsOldAndRestartsNew(t *testing.T) {
	root := t.TempDir()
	old := OldDir(root)
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, FileName), []byte("老副本"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeOps{pids: []uint32{777}} // findFn 桩无视路径：老路径"有实例在跑"
	g, err := f.manager(root).Migrate()
	if err != nil {
		t.Fatalf("搬家失败：%v", err)
	}
	if g.Stopped != 1 || !g.Restarted {
		t.Fatalf("停旧起新的账不对：%+v", g)
	}
	if len(f.stopped) != 1 || f.stopped[0] != 777 {
		t.Fatalf("没停老实例：%v", f.stopped)
	}
	if len(f.started) != 1 || f.started[0] != ExePath(root) {
		t.Fatalf("起的不是新路径：%v", f.started)
	}
}

// TestStartRecordsLedger：Start 释放后必须把账记上（没账 = 判据红的现场）。
func TestStartRecordsLedger(t *testing.T) {
	root := t.TempDir()
	f := &fakeOps{}
	if _, err := f.manager(root).Start(); err != nil {
		t.Fatalf("启动失败：%v", err)
	}
	led, err := ledger.ReadOwnLedger(root)
	if err != nil {
		t.Fatal(err)
	}
	if e := led.Entries[Subdir]; e == nil || e.Takeovers[Version].ExeSHA256 != EmbeddedSHA256() {
		t.Fatalf("Start 没记落位账：%+v", e)
	}
}
