package ui

import (
	"slices"
	"path/filepath"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
)

func unexpectedImportPreview(t *testing.T) func(string, string, string, func(string, func(func(error)), error)) {
	return func(string, string, string, func(string, func(func(error)), error)) {
		t.Fatal("unexpected import preview")
	}
}

func TestPickerCancelDoesNotReopen(t *testing.T) {
	m := NewModel()
	var finish func(string, error)
	calls := 0
	m.BindImportLink(ImportLinkActions{Preview: unexpectedImportPreview(t), Pick: func(id string, done func(string, error)) {
		if id != "airsnip" {
			t.Fatalf("unexpected picker target %q", id)
		}
		calls++
		finish = done
	}})
	p := ui.NewPage(ui.PageConfig{View: func(c ui.C) {
		ui.Column(c).Fill().Children(func() { m.importEntry(c, "airsnip"); m.importPanel(c, "airsnip") })
	}})
	s, err := headless.Open(ui.Configure(p, app.Config{Width: 680, Height: 480}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	for i := 1; i <= 2; i++ {
		f := visualFrame(t, d)
		for _, h := range f.Hits {
			if h.Label == "选择版本目录" {
				if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
					t.Fatal(err)
				}
				break
			}
		}
		visualFrame(t, d)
		visualFrame(t, d)
		if calls != i || finish == nil {
			t.Fatalf("opened %d times, want %d", calls, i)
		}
		finish("", nil)
		for range 3 {
			visualFrame(t, d)
		}
		if calls != i {
			t.Fatal("cancel reopened picker")
		}
	}
}

func TestRufusPreviewUsesDetectedVersionAndRequiresConfirmation(t *testing.T) {
	m := NewModel()
	const path = "rufus.exe"
	const summary = "Rufus 4.8 · rufus.exe"
	applied := false
	m.BindImportLink(ImportLinkActions{
		Pick: func(id string, done func(string, error)) {
			if id != "rufus" {
				t.Fatalf("unexpected picker target %q", id)
			}
			done(path, nil)
		},
		Preview: func(id, source, version string, done func(string, func(func(error)), error)) {
			if id != "rufus" || source != path || version != "" {
				t.Fatalf("unexpected preview: %q %q %q", id, source, version)
			}
			done(summary, func(func(error)) { applied = true }, nil)
		},
	})
	p := ui.NewPage(ui.PageConfig{View: func(c ui.C) {
		ui.Column(c).Fill().Children(func() { m.importEntry(c, "rufus"); m.importPanel(c, "rufus") })
	}})
	d, err := app.NewDriver(ui.Configure(p, app.Config{Width: 800, Height: 680}), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	click := func(label string) {
		t.Helper()
		h := visualHit(t, visualFrame(t, d), gfx.RoleButton, label)
		if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
			t.Fatal(err)
		}
		visualFrame(t, d)
	}
	if b := buttons(t, d); !slices.Equal(b, []string{"导入本地 exe"}) {
		t.Fatalf("unexpected collapsed controls: %v", b)
	}
	click("导入本地 exe")
	click("选择程序文件")
	click("预览导入")
	visualLabel(t, visualFrame(t, d), summary)
	click("取消导入")
	if applied {
		t.Fatal("preview or cancellation applied import")
	}
	if b := buttons(t, d); !slices.Equal(b, []string{"导入本地 exe"}) {
		t.Fatalf("unexpected controls after cancel: %v", b)
	}
}

func TestHostedShortcutAndImportOnSeparateTabs(t *testing.T) {
	appdataDir := t.TempDir()
	t.Setenv("APPDATA", appdataDir)
	t.Setenv("GUIXU_DATA_ROOT", filepath.Join(appdataDir, "guixu"))
	m := NewModel()
	var finish func(string, error)
	m.BindImportLink(ImportLinkActions{Pick: func(string, func(string, error)) { t.Fatal("unexpected picker") }, Preview: unexpectedImportPreview(t), Link: func(id string, done func(string, error)) {
		if id != "airsnip" {
			t.Fatalf("unexpected shortcut target %q", id)
		}
		finish = done
	}})
	p := ui.NewPage(ui.PageConfig{View: func(c ui.C) {
		ui.Column(c).Fill().Children(func() { m.hostedControls(c, "airsnip") })
	}})
	d, err := app.NewDriver(ui.Configure(p, app.Config{Width: 800, Height: 680}), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	const link, pick = "创建桌面快捷方式", "选择版本目录"
	if b := buttons(t, d); slices.Contains(b, pick) {
		t.Fatal("console exposes version import")
	}
	h := visualHit(t, visualFrame(t, d), gfx.RoleButton, link)
	if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
		t.Fatal(err)
	}
	visualFrame(t, d)
	if finish == nil {
		t.Fatal("shortcut action was not invoked")
	}
	m.hostedTab = managedVersions
	finish("AirSnip.lnk", nil)
	if b := buttons(t, d); !slices.Contains(b, pick) || slices.Contains(b, link) {
		t.Fatalf("unexpected version controls: %v", b)
	}
	m.hostedTab = ""
	visualLabel(t, visualFrame(t, d), "已创建：AirSnip.lnk（指向生效版本真身，换版本时自动跟链）")
}

func TestHostedImportPlacement(t *testing.T) {
	for _, tc := range []struct{ id, entry string }{{"airsnip", "选择版本目录"}, {"rufus", "导入本地 exe"}} {
		t.Run(tc.id, func(t *testing.T) {
			appdataDir := t.TempDir()
			t.Setenv("APPDATA", appdataDir)
			t.Setenv("GUIXU_DATA_ROOT", filepath.Join(appdataDir, "guixu"))
			m := NewModel()
			m.hostedTab = managedVersions
			m.BindImportLink(ImportLinkActions{
				Pick:    func(_ string, done func(string, error)) { done("source", nil) },
				Preview: unexpectedImportPreview(t),
			})
			panel := HostedVersionPanel{Load: func(string) ([]LocalVersionRow, error) { return nil, nil }, OpenRepository: func(string) error { return nil }}
			m.SetVersionsPanel(func(c ui.C, id string) { panel.View(c, id, m) })
			p := ui.NewPage(ui.PageConfig{View: func(c ui.C) {
				ui.Column(c).Fill().Children(func() { m.hostedControls(c, tc.id) })
			}})
			d, err := app.NewDriver(ui.Configure(p, app.Config{Width: 1000, Height: 680}), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			f := visualFrame(t, d)
			entry := visualHit(t, f, gfx.RoleButton, tc.entry).Bounds
			refresh := visualHit(t, f, gfx.RoleButton, "刷新本地版本").Bounds
			repo := visualHit(t, f, gfx.RoleButton, "打开官方仓库").Bounds
			if refresh.Y != entry.Y || entry.Y != repo.Y || entry.X < refresh.X+refresh.Width || repo.X < entry.X+entry.Width {
				t.Fatalf("toolbar order: refresh=%v import=%v repository=%v", refresh, entry, repo)
			}
			if err := d.Click(entry.X+entry.Width/2, entry.Y+entry.Height/2); err != nil {
				t.Fatal(err)
			}
			visualFrame(t, d)
			f = visualFrame(t, d)
			firstControl := "取消导入"
			if tc.id == "rufus" {
				firstControl = "选择程序文件"
			}
			control := visualHit(t, f, gfx.RoleButton, firstControl).Bounds
			if control.Y < refresh.Y+refresh.Height {
				t.Fatalf("form overlaps toolbar: control=%v refresh=%v", control, refresh)
			}
		})
	}
}
