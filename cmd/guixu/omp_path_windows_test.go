package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"golang.org/x/sys/windows/registry"
	"guixu/internal/environment/detect"
	"guixu/internal/environment/standalone"
)

func ompPathFixture(t *testing.T) (*ompPathStore, registry.Key, registry.Key, string) {
	t.Helper()
	base := `Software\guixu-test-` + filepath.Base(filepath.Dir(t.TempDir())) + `-` + strings.ReplaceAll(t.Name(), "/", "-")
	keys := []string{base + `-user`, base + `-system`, base + `-state`}
	for _, name := range keys {
		t.Cleanup(func() { _ = registry.DeleteKey(registry.CURRENT_USER, name) })
	}
	open := func(name string) registry.Key {
		k, existed, err := registry.CreateKey(registry.CURRENT_USER, name, registry.ALL_ACCESS)
		if err != nil || existed {
			t.Fatalf("test key: existed=%v err=%v", existed, err)
		}
		t.Cleanup(func() { k.Close() })
		return k
	}
	user, machine := open(keys[0]), open(keys[1])
	if err := machine.SetStringValue("PATHEXT", ".EXE;.CMD"); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "omp.exe")
	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}
	return &ompPathStore{registry.CURRENT_USER, registry.CURRENT_USER, keys[0], keys[1], keys[2], func() error { return nil }}, user, machine, target
}

func TestOMPPathConflictAndUndo(t *testing.T) {
	store, user, machine, target := ompPathFixture(t)
	old := t.TempDir()
	if err := os.WriteFile(filepath.Join(old, "omp.cmd"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := machine.SetStringValue("Path", old); err != nil {
		t.Fatal(err)
	}
	if _, err := store.preview(target, false); err == nil || !strings.Contains(err.Error(), "系统 PATH") {
		t.Fatalf("system conflict: %v", err)
	}
	if _, _, err := user.GetStringValue("Path"); !errors.Is(err, registry.ErrNotExist) {
		t.Fatalf("user PATH written: %v", err)
	}
	if err := machine.DeleteValue("Path"); err != nil {
		t.Fatal(err)
	}
	if err := user.SetExpandStringValue("Path", `%USERPROFILE%\bin;`+old); err != nil {
		t.Fatal(err)
	}
	p, err := store.preview(target, false)
	if err != nil {
		t.Fatal(err)
	}
	edited := p.before.raw + `;C:\later`
	if err := user.SetExpandStringValue("Path", edited); err != nil {
		t.Fatal(err)
	}
	if err, _ := store.apply(p, false); err == nil {
		t.Fatal("stale preview accepted")
	}
	p, err = store.preview(target, false)
	if err != nil {
		t.Fatal(err)
	}
	if err, _ := store.apply(p, false); err != nil {
		t.Fatal(err)
	}
	raw, kind, err := user.GetStringValue("Path")
	if raw != p.receipt.Entry+";"+edited || kind != registry.EXPAND_SZ || err != nil {
		t.Fatalf("switched: %q %d %v", raw, kind, err)
	}
	t.Setenv("PATH", raw)
	t.Setenv("PATHEXT", ".EXE;.CMD")
	if hit, err := exec.LookPath("omp"); err != nil || !cliSamePath(hit, target) {
		t.Fatalf("changed PATH resolves to %q, err=%v", hit, err)
	}
	if err := user.SetExpandStringValue("Path", raw+`;"C:\later;quoted";C:\new`); err != nil {
		t.Fatal(err)
	}
	undo, err := store.preview("", true)
	if err != nil {
		t.Fatal(err)
	}
	if err, _ := store.apply(undo, true); err != nil {
		t.Fatal(err)
	}
	raw, kind, err = user.GetStringValue("Path")
	if raw != edited+`;"C:\later;quoted";C:\new` || kind != registry.EXPAND_SZ || err != nil {
		t.Fatalf("restored: %q %d %v", raw, kind, err)
	}
}

func TestOMPPathConfirmation(t *testing.T) {
	store, user, machine, target := ompPathFixture(t)
	old := filepath.Join(t.TempDir(), "omp.cmd")
	if err := os.WriteFile(old, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := user.SetStringValue("Path", filepath.Dir(old)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("PATH", "")
	t.Setenv("PI_INSTALL_DIR", "")
	t.Setenv("NPM_CONFIG_PREFIX", "")
	inv := new(app.Invalidator)
	manager := &cliPageFixture{installed: standalone.Installed{Path: target, Version: "1.0.0"}}
	open := func() (*headless.Session, envFrame) {
		t.Helper()
		view := aiCLIView(inv, func(context.Context, string) (detect.ToolInfo, error) {
			return detect.ToolInfo{Path: old, Version: "0.9.0", Status: detect.StatusInstalled}, nil
		}, environmentLinks{}, manager, nil, store)
		s, err := headless.Open(ui.Configure(ui.NewPage(ui.PageConfig{Invalidator: inv, EllipsisTooltips: true, View: view}), app.Config{Width: 680, Height: 690}), nil, headless.Options{})
		if err != nil {
			t.Fatal(err)
		}
		return s, envFrame{t: t, d: s.Driver()}
	}
	s, f := open()
	t.Cleanup(func() { s.Close() })
	f.see("终端默认 omp")
	f.see("外部安装 · 来源未确认 · 0.9.0")
	f.see("已发现 2 份")
	f.click("设为默认 omp")
	f.see("切换目标：")
	if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
		if err := s.Screenshot(filepath.Join(dir, "omp-path-confirmation.png")); err != nil {
			t.Fatal(err)
		}
	}
	f.see(target)
	if raw, _, err := user.GetStringValue("Path"); err != nil || raw != filepath.Dir(old) {
		t.Fatalf("PATH changed before confirmation: %q %v", raw, err)
	}
	f.click("取消切换")
	f.click("设为默认 omp")
	f.click("确认设为默认")
	f.see("用户 PATH 已保存")
	f.see("归墟独立版 · 1.0.0")
	f.see("用户 PATH · 已切换到归墟独立版")
	f.see("已发现 2 份")
	f.see("0.9.0")
	f.hide("归墟进程检测结果")
	if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
		f.see("终端默认 omp")
		if err := s.Screenshot(filepath.Join(dir, "omp-path-active.png")); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	s, f = open()
	f.see("归墟独立版 · 1.0.0")
	f.click("移除归墟 PATH 条目")
	f.see("不卸载任何版本")
	f.click("确认移除 PATH 条目")
	f.see("用户 PATH 已保存")
	f.see("外部安装 · 来源未确认 · 0.9.0")
	if raw, _, err := user.GetStringValue("Path"); err != nil || raw != filepath.Dir(old) {
		t.Fatalf("PATH not restored: %q %v", raw, err)
	}
	if err := machine.SetStringValue("Path", filepath.Dir(old)); err != nil {
		t.Fatal(err)
	}
	f.click("重新检测")
	f.see("系统 PATH 优先")
	f.hide("设为默认 omp")
}
