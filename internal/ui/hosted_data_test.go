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
		"config.db":      "db",
		"vault.json":     "v",
		"logs/motty.log": "log",
	} {
		if err := os.WriteFile(filepath.Join(base, filepath.FromSlash(f)), []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	m := NewModel()
	m.Select("motty")
	m.SetHostedDataDirs(func(id string) []HostedDataDir {
		if id == "motty" {
			return []HostedDataDir{{Path: base, Label: "程序数据"}}
		}
		return nil
	})
	m.SetHostedDataDescribe(func(_, rel string) string {
		switch rel {
		case "config.db":
			return "主机配置"
		case "logs":
			return "运行日志目录"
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
	has := func(v string) bool {
		for _, l := range visualFrame(t, d).Labels {
			if l.Value == v {
				return true
			}
		}
		return false
	}

	click("数据目录")
	// 顶层文件默认展开、目录成行、用途标注出现。
	if !has("config.db") || !has("vault.json") {
		t.Fatal("顶层文件应默认列出")
	}
	if !has("logs\\") {
		t.Fatal("目录行缺失")
	}
	if !has("主机配置") || !has("运行日志目录") {
		t.Fatal("用途说明没显示")
	}
	// 目录默认收起：其内文件不出现。
	if has("motty.log") {
		t.Fatal("未展开时目录内文件不该出现")
	}
	// 展开 logs 目录 → 里面文件出现。
	click("展开")
	if !has("motty.log") {
		t.Fatal("展开目录后应列出其内文件")
	}
	// 打开：任一「打开」把路径交给注入回调，且落在该家数据目录内。
	h := visualHit(t, visualFrame(t, d), gfx.RoleButton, "打开")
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
	m.SetHostedDataDirs(func(string) []HostedDataDir { return nil })
	d := visualDriver(t, NewShell(), m.Hosted)
	frame := visualFrame(t, d)
	for _, h := range frame.Hits {
		if h.Role == gfx.RoleButton && h.Label == "数据目录" {
			t.Fatal("没声明数据目录的家不该出现该页签")
		}
	}
}
