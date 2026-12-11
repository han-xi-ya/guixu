package ui

import (
	"testing"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

func TestGlobalSearchFromSettings(t *testing.T) {
	isolateRoot(t)
	s, m := NewShell(), NewModel()
	m.AddApplicationPage(NavItem{ID: "nettest", Label: "网络测试", Category: "network"})
	s.GoTo(PageSettings)
	s.OnPalette = func() {
		s.GoTo(PageHome)
		m.FocusWorkbenchSearch()
	}
	d := workbenchDriver(t, func(c ui.C) {
		s.Page(c, func(c ui.C) {
			if s.Current() == PageHome {
				m.Page(c, func(id string) { s.Select(id, PageHosted) })
			}
		})
	})
	if err := d.ActivateWindow(); err != nil {
		t.Fatal(err)
	}
	if err := d.Chord(gfx.ModifierControl, "k"); err != nil {
		t.Fatal(err)
	}
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if err := d.Type("nettest"); err != nil {
		t.Fatal(err)
	}
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if s.Current() != PageHome || m.workbenchQuery != "nettest" {
		t.Fatalf("Ctrl+K 未将输入送到全局检索：page=%v query=%q", s.Current(), m.workbenchQuery)
	}
}
