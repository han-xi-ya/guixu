package ui

import (
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"guixu/internal/spec"
	"testing"
)

func TestTransferNavigationAndCancel(t *testing.T) {
	isolateRoot(t)
	m := NewModel()
	m.SetRemoteLoader(func(_ string, deliver func(RemoteVersions)) {
		deliver(RemoteVersions{Rows: []VersionRow{{Version: "1.0"}}})
	})
	var progress *DownloadProgress
	var done func(error)
	m.SetVersionActions(VersionActions{Run: func(id, v string, _ bool, _ spec.PackageVariant, _ bool, p *DownloadProgress, cb func(error)) {
		progress = p
		done = cb
	}})
	selected := "airsnip"
	d := visualDriver(t, NewShell(), func(c ui.C) {
		ui.Column(c).Fill().Children(func() { m.versionList(c, selected, m.remoteVersions(selected, false)) })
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
	click("安装")
	progress.Report(25, 100)
	selected = "bcu"
	for _, h := range visualFrame(t, d).Hits {
		if h.Role == gfx.RoleProgressBar || h.Label == "取消下载" {
			t.Fatalf("other application exposed transfer: %s", h.Label)
		}
	}
	selected = "airsnip"
	visualLabel(t, visualFrame(t, d), "已接收 25 B / 100 B · 25%")
	click("取消下载")
	if err := progress.Context().Err(); err == nil {
		t.Fatal("transfer still live")
	} else {
		done(err)
	}
	visualLabel(t, visualFrame(t, d), "已取消安装：airsnip 1.0")
}
