package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"golang.org/x/sys/windows"
	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/ledger"
	"guixu/internal/spec"
	gx "guixu/internal/ui"
)

// 判据：截图类软件（airsnip/sniplite）在轮盘/托盘里点击=直接触发截图，
// 不再"先启动"；两家机制不同（WM_COMMAND / 命令行）但入口同一个。
func TestWheelQuickTriggerScreenshotApps(t *testing.T) {
	for _, tc := range []struct{ id, verb string }{{"airsnip", "shot"}, {"sniplite", "capture"}} {
		s, ok := spec.Get(tc.id)
		if !ok {
			t.Fatalf("%s 没登记", tc.id)
		}
		if s.QuickVerb != tc.verb {
			t.Errorf("%s 的快捷动作应为 %q，实际 %q", tc.id, tc.verb, s.QuickVerb)
		}
		if a, ok := engine.ActionByVerb(s, tc.verb); !ok || a.Label != "截图" {
			t.Errorf("%s 缺少可上屏的截图动作：%+v", tc.id, a)
		}
	}
	root := t.TempDir()
	// sniplite 是命令行型：落了位就能直接发起，不需要在场实例。
	s, _ := spec.Get("sniplite")
	if a, _ := engine.ActionByVerb(s, "capture"); len(a.LaunchArgs) == 0 {
		t.Fatal("sniplite 的截图动作应声明命令行参数（它不收 WM_COMMAND）")
	}
	dir := dataroot.VersionDirIn(root, s.ID, "1.0.0")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(sys, "whoami.exe")) // 无害替身：带参照跑、立刻退出
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, s.Process.Exe), b, 0o644); err != nil {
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
	w := newWheelPage(root, new(app.Invalidator))
	defer w.close()
	if err := launchWheelEntry(wheelEntry{Feature: "sniplite"}, w.apps); err != nil {
		t.Fatalf("点击截图条目应直接发起： %v", err)
	}
	// 条目卡片必须说清"点了会截图"，不许还写"启动当前生效版本"。
	if got := w.wheelDetail(wheelEntry{Label: "s", Feature: "sniplite"}); !strings.Contains(got, "点击直接截图") {
		t.Errorf("条目说明不对：%q", got)
	}
	if got := w.wheelDetail(wheelEntry{Label: "a", Feature: "argus"}); !strings.Contains(got, "启动当前生效版本") {
		t.Errorf("无快捷动作的条目仍应显示启动语义：%q", got)
	}
	if got := w.wheelDetail(wheelEntry{Label: wheelWindowLabel, Feature: spec.WheelWindow}); !strings.Contains(got, "主窗口") {
		t.Errorf("打开归墟条目说明不对：%q", got)
	}
}

func TestWheelLaunchManagedApplication(t *testing.T) {
	root := t.TempDir()
	apps := wheelAppCatalog(root)
	entry := wheelEntry{Feature: "airsnip"}
	if err := launchWheelEntry(entry, apps); err == nil {
		t.Fatal("launched without active version")
	}
	// 打开归墟窗口：窗口未就绪时如实报错；注入恢复回调后只唤回窗口，不切页。
	if err := launchWheelEntry(wheelEntry{Feature: spec.WheelWindow}, apps); err == nil || !strings.Contains(err.Error(), "主窗口尚未就绪") {
		t.Fatalf("打开归墟应为可唤回条目且未就绪时报错：%v", err)
	}
	restored := 0
	setWheelWindowRestorer(func() { restored++ })
	if err := launchWheelEntry(wheelEntry{Feature: spec.WheelWindow}, apps); err != nil || restored != 1 {
		t.Fatalf("打开归墟没有恢复窗口：%v %d", err, restored)
	}
	setWheelWindowRestorer(nil)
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
	// argus 没有快捷动作（点=启动），airsnip/sniplite 走下面的快捷触发用例。
	entry = wheelEntry{Feature: "argus"}
	apps = wheelAppCatalog(root)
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

func TestTraySystemToolChoices(t *testing.T) {
	root := t.TempDir()
	if err := gx.SeedTrayDefaults(root); err != nil {
		t.Fatal(err)
	}
	p := gx.NewSettings(root)
	newTrayMenuHost(p, nil, nil, nil)
	page := ui.NewPage(ui.PageConfig{View: p.Page})
	d, err := app.NewDriver(ui.Configure(page, app.Config{Width: 980, Height: 1280}), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	click := wheelClicker(t, d)
	hasChoice := func(name string) bool {
		for _, hit := range d.Snapshot().Hits {
			if hit.Label == name {
				return true
			}
		}
		return false
	}
	click("托盘菜单")
	click("添加应用或系统工具")
	for _, name := range []string{"系统 hosts 文件", "网络适配器管理", "系统环境变量", "控制面板", "注册表编辑器", "Windows 防火墙", "计算机管理"} {
		if !hasChoice(name) {
			t.Fatalf("托盘选择器缺少 %s", name)
		}
	}
	click("控制面板")
	click("添加应用或系统工具")
	if hasChoice("控制面板") {
		t.Fatal("已添加的系统工具仍在候选中")
	}
	click("网络适配器管理")
	click("添加应用或系统工具")
	click("Windows 防火墙")
	saved, err := gx.LoadTrayEntries(root)
	if err != nil || len(saved) != 8 || saved[6].Feature != "system:control" || saved[7].Feature != "system:network" {
		t.Fatalf("托盘应保留原有六项，只接受两次添加：%+v, %v", saved, err)
	}
}
