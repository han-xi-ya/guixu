package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

func TestHostedDataDirTab(t *testing.T) {
	base := filepath.Join(t.TempDir(), "motty")
	if err := os.MkdirAll(filepath.Join(base, "logs"), 0o700); err != nil {
		t.Fatal(err)
	}
	for f, c := range map[string]string{
		"logs/motty.log": "log",
		"config.db":      "db",
		"vault.json":     "v",
	} {
		if err := os.WriteFile(filepath.Join(base, filepath.FromSlash(f)), []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	m := NewModel()
	m.Select("motty")
	m.SetHostedDataDir(func(id string) string {
		if id == "motty" {
			return base
		}
		return ""
	})
	var opened string
	m.OnOpenHostedDir = func(p string) error { opened = p; return nil }

	d := visualDriver(t, NewShell(), m.Hosted)
	click := func(label string) {
		t.Helper()
		h := visualHit(t, visualFrame(t, d), gfx.RoleButton, label)
		if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
			t.Fatal(err)
		}
		visualFrame(t, d)
	}

	// 有数据目录 → 出现「数据目录」页签。
	click("数据目录")
	frame := visualFrame(t, d)
	visualLabel(t, frame, "logs\\") // 目录级直接成行
	// 文件默认折叠：能看到"文件"分组与"N 个"折叠钮，但看不到具体文件名。
	visualLabel(t, frame, "文件")
	for _, l := range frame.Labels {
		if l.Value == "config.db" || l.Value == "vault.json" {
			t.Fatalf("文件不该在折叠前就出现：%s", l.Value)
		}
	}
	click("展开 2 个")
	frame = visualFrame(t, d)
	visualLabel(t, frame, "config.db")
	visualLabel(t, frame, "vault.json")

	// 打开：任一「打开」把路径交给注入回调，且落在该家数据目录内。
	h := visualHit(t, frame, gfx.RoleButton, "打开")
	if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
		t.Fatal(err)
	}
	if opened == "" || !strings.HasPrefix(opened, base) {
		t.Fatalf("打开回调收到 %q，期望在 %s 内", opened, base)
	}

	// 复制路径：根行「复制路径」写入剪贴板。
	click("复制路径")
	if got, err := app.ClipboardText(); err != nil || got != base {
		t.Fatalf("剪贴板=%q err=%v，期望根目录 %q", got, err, base)
	}
}

// 没有已声明数据目录的家：不出现「数据目录」页签。
func TestHostedDataDirTabHiddenWithoutDir(t *testing.T) {
	m := NewModel()
	m.Select("airsnip")
	m.SetHostedDataDir(func(string) string { return "" })
	d := visualDriver(t, NewShell(), m.Hosted)
	frame := visualFrame(t, d)
	for _, h := range frame.Hits {
		if h.Role == gfx.RoleButton && h.Label == "数据目录" {
			t.Fatal("没声明数据目录的家不该出现该页签")
		}
	}
}
