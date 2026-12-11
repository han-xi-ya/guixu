package ui

import (
	"testing"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"guixu/internal/spec"
)

func TestModuleCatalogOpensRegisteredPageOnce(t *testing.T) {
	m := &Model{}
	tool := NavItem{ID: "nettest", Label: "网络测试", Category: "A"}
	m.AddApplicationPage(tool)
	m.AddApplicationPage(tool)
	air, ok := spec.Get("airsnip")
	if !ok {
		t.Fatal("缺少 AirSnip 登记")
	}
	m.AddApplicationPage(NavItem{ID: air.ID, Label: "重复入口", Category: tool.Category})
	var calls []string
	d := workbenchDriver(t, func(c ui.C) {
		m.moduleCatalog(c, func(id string) { calls = append(calls, id) })
	})
	found := 0
	for _, node := range d.Accessibility() {
		if node.Role != gfx.RoleButton {
			continue
		}
		switch node.Label {
		case "打开重复入口":
			t.Fatal("软件和工具之间未按 ID 去重")
		case "打开网络测试":
			found++
			if err := d.Click(node.Bounds.X+node.Bounds.Width/2, node.Bounds.Y+node.Bounds.Height/2); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if found != 1 || len(calls) != 1 || calls[0] != tool.ID {
		t.Fatalf("入口数 %d，单击打开 %v", found, calls)
	}
}
