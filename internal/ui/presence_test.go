package ui

import (
	"strings"
	"testing"

	"github.com/vivaui/viva/ui"
	"guixu/internal/ledger"
)

func TestPresenceOnWorkbenchAndHostedHeader(t *testing.T) {
	const id = "airsnip"
	seed(t, isolateRoot(t), id, "1.1.2", ledger.KindFetch, true)
	m := NewModel()
	m.workbenchQuery = id
	m.Select(id)
	hosted := false
	d := workbenchDriver(t, func(c ui.C) {
		if hosted {
			m.Hosted(c)
			return
		}
		m.Page(c, func(string) {})
	})
	for _, step := range []struct {
		open   bool
		status string
	}{
		{false, "正在查询运行状态"},
		{false, "外部实例运行"},
		{true, "外部实例运行"},
		{true, "运行中"},
	} {
		hosted = step.open
		if step.status != "正在查询运行状态" {
			m.SetPresence(map[string]string{id: step.status, "crossdesk": "未运行"})
		}
		if err := d.Paint(); err != nil {
			t.Fatal(err)
		}
		text := screenText(t, d)
		if !strings.Contains(text, step.status) || strings.Contains(text, "未运行") {
			t.Fatalf("hosted=%v: want selected software status %q, got %s", hosted, step.status, text)
		}
	}
}
