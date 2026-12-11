package ui

import (
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"

	"guixu/internal/ledger"
	"guixu/internal/spec"
)

func TestHostedConsoleAndVersionNavigation(t *testing.T) {
	const id, installed = "airsnip", "1.1.2"
	seed(t, isolateRoot(t), id, installed, ledger.KindFetch, true)
	m := NewModel()
	m.Select(id)
	requests := 0
	m.SetRemoteLoader(func(_ string, deliver func(RemoteVersions)) {
		requests++
		deliver(RemoteVersions{Rows: []VersionRow{{Version: "9.0", Tag: "v9.0"}}})
	})
	s, _ := spec.Get(id)
	var target, verb string
	m.SetActionRunner(func(i, v string) (bool, string) {
		target, verb = i, v
		return true, "已送达"
	})
	d := visualDriver(t, NewShell(), m.Hosted)
	frame := visualFrame(t, d)
	visualLabel(t, frame, "所选版本："+installed)
	visualLabel(t, frame, "已托管")
	for _, l := range frame.Labels {
		if l.Value == "托管程序："+s.Process.Exe || l.Value == "本地安装版本" {
			t.Fatalf("默认控制台泄露折叠或版本内容：%s", l.Value)
		}
	}
	click := func(label string) {
		t.Helper()
		h := visualHit(t, visualFrame(t, d), gfx.RoleButton, label)
		if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
			t.Fatal(err)
		}
		visualFrame(t, d)
	}
	if requests != 0 {
		t.Fatal("打开控制台不应请求上游")
	}
	click(s.Actions[0].Label)
	if target != id || verb != s.Actions[0].Verb {
		t.Fatalf("操作目标错误：%s %s", target, verb)
	}
	click("▸ 关于 " + s.NameCN)
	visualLabel(t, visualFrame(t, d), "托管程序："+s.Process.Exe)
	// 关于区：GitHub 源要画完整地址，复制与打开都可用；打开走注入回调，不真开浏览器。
	repoURL := s.Source.RepositoryURL()
	var opened string
	m.SetVersionActions(VersionActions{OpenRelease: func(url string) error { opened = url; return nil }})
	visualLabel(t, visualFrame(t, d), "上游仓库："+repoURL)
	click("复制")
	visualLabel(t, visualFrame(t, d), "已复制完整仓库地址")
	if got, err := app.ClipboardText(); err != nil || got != repoURL {
		t.Fatalf("复制进剪贴板的是 %q（err=%v），期望完整地址 %q", got, err, repoURL)
	}
	click("打开")
	if opened != repoURL {
		t.Fatalf("打开按钮没把完整地址交给注入回调：%q", opened)
	}
	click("版本管理")
	visualLabel(t, visualFrame(t, d), "本地安装版本")
	if requests != 1 {
		t.Fatalf("打开版本管理后请求上游 %d 次", requests)
	}
	click("控制台")
	click("版本管理")
	if requests != 1 {
		t.Fatal("重新打开版本管理时没有复用已加载的版本")
	}
}
