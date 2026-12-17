package ui

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"guixu/internal/spec"
)

func TestHostedVersionActionsVisual(t *testing.T) {
	appdataDir := t.TempDir()
	t.Setenv("APPDATA", appdataDir)
	t.Setenv("GUIXU_DATA_ROOT", filepath.Join(appdataDir, "guixu"))
	const id, v, page = "example", "1.2.3", "https://github.com/example/tool/releases/tag/v1.2.3"
	m := &Model{}
	installed, loads := false, 0
	m.SetRemoteLoader(func(_ string, deliver func(RemoteVersions)) {
		loads++
		deliver(RemoteVersions{FetchedAt: "12:30", Rows: []VersionRow{{Version: v, Installed: installed, ReleaseURL: page}}})
	})
	var opened string
	var done func(error)
	var removal bool
	var progress *DownloadProgress
	m.SetVersionActions(VersionActions{
		OpenRelease: func(url string) error { opened = url; return nil },
		Run: func(target, version string, uninstall bool, _ spec.PackageVariant, _ bool, transfer *DownloadProgress, cb func(error)) {
			progress = transfer
			if target != id || version != v || done != nil {
				t.Fatalf("错误或重复的操作：%s@%s", target, version)
			}
			done, removal = cb, uninstall
		},
	})
	state := m.remoteVersions(id, false)
	d := visualDriver(t, NewShell(), func(c ui.C) {
		ui.Column(c).Fill().Children(func() { m.versionList(c, id, state) })
	})
	if err := d.Resize(1000, 640); err != nil {
		t.Fatal(err)
	}
	click := func(label string) {
		t.Helper()
		h := visualHit(t, visualFrame(t, d), gfx.RoleButton, label)
		if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
			t.Fatal(err)
		}
		visualFrame(t, d)
	}
	click("↗")
	if opened != page {
		t.Fatalf("发布页 = %q", opened)
	}
	click("安装")
	if done == nil || removal {
		t.Fatal("未执行按版本安装")
	}
	visualLabel(t, visualFrame(t, d), "正在安装："+id+" "+v)
	visualLabel(t, visualFrame(t, d), "等待下载进度…")
	if bar := visualHit(t, visualFrame(t, d), gfx.RoleProgressBar, "下载进度"); bar.Range.Set {
		t.Fatal("收到首个进度样本前不应显示百分比")
	}
	progress.Report(2048, -1)
	visualLabel(t, visualFrame(t, d), "已接收 2.0 KiB · 总大小未知")
	if bar := visualHit(t, visualFrame(t, d), gfx.RoleProgressBar, "下载进度"); bar.Range.Set {
		t.Fatalf("未知长度不应有百分比：%+v", bar.Range)
	}
	progress.Report(32<<20, 1<<30)
	visualLabel(t, visualFrame(t, d), "已接收 32.00 MiB / 1.00 GiB · 3%")
	progress.Report(100, 100)
	visualLabel(t, visualFrame(t, d), "已接收 100 B · 等待任务完成")
	if bar := visualHit(t, visualFrame(t, d), gfx.RoleProgressBar, "下载进度"); !bar.Range.Set || bar.Range.Now < 98.99 || bar.Range.Now > 99.01 {
		t.Fatalf("落位前的进度条：%+v", bar.Range)
	}
	installed = true
	done(nil)
	for _, hit := range visualFrame(t, d).Hits {
		if hit.Role == gfx.RoleProgressBar {
			t.Fatal("完成安装后仍在显示传输")
		}
	}
	done = nil
	click("卸载")
	click("取消")
	if done != nil || loads != 2 {
		t.Fatal("取消卸载不应修改或刷新")
	}
	click("卸载")
	click("确认卸载")
	if done == nil || !removal {
		t.Fatal("确认后未执行卸载")
	}
	done(errors.New("版本正在使用"))
	visualLabel(t, visualFrame(t, d), "卸载失败："+id+" "+v+" · 版本正在使用")
	if loads != 3 {
		t.Fatalf("完成操作后未重新取数：%d", loads)
	}
}

func TestPackageChoiceVisual(t *testing.T) {
	for _, tc := range []struct {
		label   string
		variant spec.PackageVariant
		replace bool
	}{
		{"安装精简版", spec.PackageSlim, false},
		{"安装独立版", spec.PackageStandalone, false},
		{"切换独立版", spec.PackageStandalone, true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			isolateRoot(t)
			m := &Model{}
			const id, version = "papertodo", "3.40"
			m.SetRemoteLoader(func(_ string, deliver func(RemoteVersions)) {
				row := VersionRow{Version: version, Installed: tc.replace, Packages: []spec.PackageChoice{{Variant: spec.PackageStandalone, Label: "独立版"}}}
				if tc.replace {
					row.InstalledPackage = "精简版"
				} else {
					row.Packages = append(row.Packages, spec.PackageChoice{Variant: spec.PackageSlim, Label: "精简版"})
				}
				deliver(RemoteVersions{Rows: []VersionRow{row}})
			})
			called := false
			m.SetVersionActions(VersionActions{Run: func(gotID, gotVersion string, uninstall bool, variant spec.PackageVariant, replace bool, p *DownloadProgress, done func(error)) {
				if called || gotID != id || gotVersion != version || uninstall || variant != tc.variant || replace != tc.replace || p == nil {
					t.Fatalf("wrong package action: %s@%s %s replace=%t", gotID, gotVersion, variant, replace)
				}
				called = true
				done(nil)
			}})
			state := m.remoteVersions(id, false)
			d := visualDriver(t, NewShell(), func(c ui.C) { m.versionList(c, id, state) })
			h := visualHit(t, visualFrame(t, d), gfx.RoleButton, tc.label)
			if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
				t.Fatal(err)
			}
			visualFrame(t, d)
			if !called {
				t.Fatal("clicked package was not dispatched")
			}
		})
	}
}
