package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

func TestWheelLaunchManagedApplication(t *testing.T) {
	root := t.TempDir()
	apps := wheelAppCatalog(root)
	entry := wheelEntry{Feature: "airsnip"}
	if err := launchWheelEntry(entry, apps); err == nil {
		t.Fatal("launched without active version")
	}
	// 自研功能页在目录里；窗口未就绪时如实报错，就绪后跳页。
	if err := launchWheelEntry(wheelEntry{Feature: "nettest"}, apps); err == nil || !strings.Contains(err.Error(), "主窗口尚未就绪") {
		t.Fatalf("nettest 应为可导航条目且未就绪时报错：%v", err)
	}
	var jumped string
	setWheelNavigator(func(id string) { jumped = id })
	defer setWheelNavigator(nil)
	if err := launchWheelEntry(wheelEntry{Feature: "speedtest"}, apps); err != nil || jumped != "speedtest" {
		t.Fatalf("跳页失败：%v %q", err, jumped)
	}
	if err := launchWheelEntry(wheelEntry{Feature: "no-such-feature"}, apps); err == nil || !strings.Contains(err.Error(), "没有独立程序") {
		t.Fatalf("未知 feature 应报旧错：%v", err)
	}

	// Use a harmless Windows executable in an isolated managed installation.
	s, _ := spec.Get(entry.Feature)
	dir := dataroot.VersionDirIn(root, s.ID, "1.0.0")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(filepath.Join(sys, "whoami.exe"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := os.Create(filepath.Join(dir, s.Process.Exe))
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(dst, src)
	if closeErr := dst.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	book := ledger.NewOwnLedger(root)
	book.RecordInstall(s.ID, "1.0.0", ledger.TakeoverRecord{})
	if err := book.SetActive(s.ID, "1.0.0", "轮盘测试"); err != nil {
		t.Fatal(err)
	}
	if err := book.Write(root); err != nil {
		t.Fatal(err)
	}
	if err := launchWheelEntry(entry, apps); err != nil {
		t.Fatal(err)
	}
}
