package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/pathinfo"
	"guixu/internal/spec"
)

// motty 生产已改用软件默认 %APPDATA%\motty（不再声明 SharedProfile）。下面两个测试用
// 合成 spec 直接驱动 prepareSharedProfile，覆盖"保留为 dormant 能力"的 junction 改道机制
// —— 高层 UpgradeHosted/SelectLocalVersion 按 id 重取 spec，拿不到这份合成配置，故直测底层。

func mottyProfileSpec() spec.Spec {
	return spec.Spec{
		ID:      "motty",
		Process: spec.ProcessRule{Exe: "motty.exe"},
		Layout:  spec.Layout{Anchor: "motty.exe"},
		Quirks:  spec.Quirks{SharedProfile: "motty-data"},
	}
}

// 旧版本目录里的便携资料被搬进 data/<id>，原位置与后续版本目录都 junction 到同一份。
func TestSharedProfileMovesAndLinks(t *testing.T) {
	s := mottyProfileSpec()
	root := t.TempDir()
	book := ledger.NewOwnLedger(root)
	old := dataroot.VersionDirIn(root, s.ID, "1.0.0")
	legacy := filepath.Join(old, s.Quirks.SharedProfile)
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "config.db"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, s.Process.Exe), []byte("MZ"), 0o600); err != nil {
		t.Fatal(err)
	}
	book.RecordInstall(s.ID, "1.0.0", ledger.TakeoverRecord{})
	if err := book.Write(root); err != nil {
		t.Fatal(err)
	}

	if err := prepareSharedProfile(root, book, s, old); err != nil {
		t.Fatal(err)
	}
	shared := dataroot.FeatureDataDirIn(root, s.ID)
	if got, err := os.ReadFile(filepath.Join(shared, "config.db")); err != nil || string(got) != "data" {
		t.Fatalf("旧便携资料没搬进 data/<id>：%q %v", got, err)
	}
	if fi, err := os.Lstat(legacy); err != nil || pathinfo.Plain(fi) {
		t.Fatalf("旧位置应已变 junction（不再普通目录）：%v", err)
	}

	// 新版本目录（带 README 包标记）也 junction 到同一份 shared。
	next := dataroot.VersionDirIn(root, s.ID, "2.0.0")
	marker := filepath.Join(next, s.Quirks.SharedProfile)
	if err := os.MkdirAll(marker, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(marker, "README.txt"), []byte("pkg"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(next, s.Process.Exe), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	book.RecordInstall(s.ID, "2.0.0", ledger.TakeoverRecord{})
	if err := book.Write(root); err != nil {
		t.Fatal(err)
	}
	if err := prepareSharedProfile(root, book, s, next); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(marker, "config.db")); err != nil || string(got) != "data" {
		t.Fatalf("新版本 junction 没指向 shared：%q %v", got, err)
	}
}

// 两份互不相干的本地便携资料：prepareSharedProfile 拒绝合并、报错（不覆盖任何一份）。
func TestSharedProfileTwoIndependentsConflict(t *testing.T) {
	s := mottyProfileSpec()
	root := t.TempDir()
	book := ledger.NewOwnLedger(root)
	for _, v := range []string{"1", "2"} {
		dir := dataroot.VersionDirIn(root, s.ID, v)
		data := filepath.Join(dir, s.Quirks.SharedProfile)
		if err := os.MkdirAll(data, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(data, "config.db"), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, s.Process.Exe), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
		book.RecordInstall(s.ID, v, ledger.TakeoverRecord{})
	}
	if err := book.Write(root); err != nil {
		t.Fatal(err)
	}
	err := prepareSharedProfile(root, book, s, filepath.Join(root, "versions", s.ID, "1"))
	if err == nil || !strings.Contains(err.Error(), "两份") {
		t.Fatalf("两份独立便携资料应拒绝合并，got %v", err)
	}
}
