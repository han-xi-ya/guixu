package ui

import (
	"os"
	"strings"
	"testing"

	"github.com/vivaui/viva/ui"
	"guixu/internal/dataroot"
	"guixu/internal/ledger"
)

// 版本卡下面的"注：生效 X：…"流水退场，但账实事实一件不许少：
// 漂移逐条照报（安装异常），账实相符也明说（红线 B5）。
func TestReceiptsBelowCardsDropFlowNotes(t *testing.T) {
	root := isolateRoot(t)
	seed(t, root, "airsnip", "1.1.2", ledger.KindFetch, true) // seed 会写账本注"生效 1.1.2：测试认定"
	m := NewModel()
	if len(m.own.Entries["airsnip"].NoteList()) == 0 {
		t.Fatal("夹具账本里没有流水注，判据测不到东西")
	}
	m.SetVersionsPanel(func(c ui.C, _ string) {
		ui.Text(c, "本地版本卡")
	})
	d := visualDriver(t, NewShell(), func(c ui.C) {
		m.hostedVersions(c, "airsnip", true, m.own.Entries["airsnip"])
	})
	frame := visualFrame(t, d)
	visualLabel(t, frame, "安装记录与本地文件一致。")
	for _, l := range frame.Labels {
		if strings.HasPrefix(l.Value, "注：") {
			t.Fatalf("卡片下方还画了流水说明：%q", l.Value)
		}
	}
}

func TestReceiptsBelowCardsKeepDrift(t *testing.T) {
	root := isolateRoot(t)
	seed(t, root, "airsnip", "1.1.2", ledger.KindFetch, true)
	// 把落位目录删掉：账还在、现场没了 ⇒ 漂移必须仍然上屏。
	if err := os.RemoveAll(dataroot.VersionDirIn(root, "airsnip", "1.1.2")); err != nil {
		t.Fatal(err)
	}
	m := NewModel()
	if len(m.driftFor("airsnip")) == 0 {
		t.Fatal("夹具没造出漂移")
	}
	m.SetVersionsPanel(func(c ui.C, _ string) {
		ui.Text(c, "本地版本卡")
	})
	d := visualDriver(t, NewShell(), func(c ui.C) {
		m.hostedVersions(c, "airsnip", true, m.own.Entries["airsnip"])
	})
	frame := visualFrame(t, d)
	drift := false
	for _, l := range frame.Labels {
		if strings.HasPrefix(l.Value, "安装异常：") {
			drift = true
		}
		if strings.HasPrefix(l.Value, "注：") {
			t.Fatalf("卡片下方还画了流水说明：%q", l.Value)
		}
	}
	if !drift {
		t.Fatal("漂移没上屏")
	}
}
