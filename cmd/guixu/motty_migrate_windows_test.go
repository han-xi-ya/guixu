package main

import (
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/dataroot"
	"guixu/internal/platform/windows/pathinfo"
	"guixu/internal/spec"
)

func TestMigrateMottyProfile(t *testing.T) {
	appdata := t.TempDir()
	t.Setenv("APPDATA", appdata) // os.UserConfigDir() 在 Windows 取 %APPDATA%
	root := t.TempDir()

	// 造旧布局:data/motty/config.db + versions/motty/1.0.0/motty-data junction→data/motty。
	shared := dataroot.FeatureDataDirIn(root, spec.AppMotty)
	if err := os.MkdirAll(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shared, "config.db"), []byte("v"), 0o600); err != nil {
		t.Fatal(err)
	}
	ver := dataroot.VersionDirIn(root, spec.AppMotty, "1.0.0")
	if err := os.MkdirAll(ver, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(ver, mottyJunctionName)
	if err := pathinfo.Junction(link, shared); err != nil {
		t.Fatal(err)
	}

	if err := migrateMottyProfile(root); err != nil {
		t.Fatal(err)
	}

	// junction 已删(不再存在或不再是联接)。
	if fi, err := os.Lstat(link); err == nil && !pathinfo.Plain(fi) {
		t.Fatal("junction 没被移除")
	}
	// 数据搬到 %APPDATA%\motty。
	if got, err := os.ReadFile(filepath.Join(appdata, spec.AppMotty, "config.db")); err != nil || string(got) != "v" {
		t.Fatalf("没搬到 AppData：%q %v", got, err)
	}
	// 旧 data/motty 已清。
	if _, err := os.Lstat(shared); err == nil {
		t.Fatal("旧 data/motty 没清掉")
	}
}

// 目标已存在:保守不覆盖,源保持原样。
func TestMigrateMottyProfileKeepsExistingDest(t *testing.T) {
	appdata := t.TempDir()
	t.Setenv("APPDATA", appdata)
	root := t.TempDir()
	shared := dataroot.FeatureDataDirIn(root, spec.AppMotty)
	if err := os.MkdirAll(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shared, "config.db"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(appdata, spec.AppMotty)
	if err := os.MkdirAll(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "config.db"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := migrateMottyProfile(root); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dst, "config.db")); string(got) != "keep" {
		t.Fatalf("目标已存在却被覆盖：%q", got)
	}
	if got, err := os.ReadFile(filepath.Join(shared, "config.db")); err != nil || string(got) != "old" {
		t.Fatalf("冲突时源不该被动：%q %v", got, err)
	}
}
