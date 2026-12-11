package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
)

// 存储页的树形目录：每行 = 树枝 + 目录名\ + 计量 + 人话说明 + 打开钮；
// 未登记目录垫后并明说"用途未登记"；versions 行可展开软件明细。
func TestStorageTreeSection(t *testing.T) {
	root := isolateRoot(t)
	mk := func(rel, content string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mk("state/guixu.json", "{}")
	mk("versions/keyviz/2.1.2/keyviz.exe", "MZ")
	mk("versions/piik/2.9.0/piik-app.exe", "MZMZ")
	mk("cache/releases.json", "{}")
	mk("mystery/weird.bin", "x")        // 未登记目录
	mk("archives/heukms/keep.rar", "r") // 退役目录：存在也不该上树

	p := NewSettings(root)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	p.storageLoaded = true
	p.report = measureStorage(ctx, root)
	p.usage = nil

	opened := make(chan string, 4)
	p.OnOpenDataDir = func(path string) error { opened <- path; return nil }

	shell := NewShell()
	pal := shell.Palette()
	page := ui.NewPage(ui.PageConfig{Theme: &pal, Invalidator: new(app.Invalidator), View: func(c ui.C) { p.storageManagement(c) }})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 1080, Height: 900}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	frame := d.Snapshot()
	var labels []string
	for _, l := range frame.Labels {
		labels = append(labels, l.Value)
	}
	joined := strings.Join(labels, "\n")
	for _, want := range []string{
		root + "\\",  // 根行带全路径（色块）
		"├─",         // 树连线字符
		"versions\\", // 目录名色块
		"个文件",        // 数量色块
		"托管软件落位（软件/版本两层）", // 人话说明
		"唯一事实源",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("树里没画出来 %q：\n%s", want, joined)
		}
	}
	if !strings.Contains(joined, "mystery\\") || !strings.Contains(joined, "用途未登记") {
		t.Fatalf("未登记目录没如实呈现：\n%s", joined)
	}
	if strings.Contains(joined, "archives\\") {
		t.Fatalf("退役的 archives 不该再上树：\n%s", joined)
	}
	// 点 versions 行内的"展开"钮 → 出现两家软件子行（钮不再单独占行）。
	if h := findLabelHit(frame, "展开"); h != nil {
		if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
			t.Fatal(err)
		}
		frame = d.Snapshot()
		var after []string
		for _, l := range frame.Labels {
			after = append(after, l.Value)
		}
		joined = strings.Join(after, "\n")
		for _, want := range []string{"keyviz\\", "│   └─"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("展开后缺软件明细 %q：\n%s", want, joined)
			}
		}
	} else {
		t.Fatalf("versions 行内没有展开钮：\n%s", joined)
	}
	// 点任意一个"打开"钮 → 回调收到的是树内真实路径。
	for _, hh := range frame.Hits {
		if hh.Label == "打开" && hh.Role == gfx.RoleButton {
			if err := d.Click(hh.Bounds.X+hh.Bounds.Width/2, hh.Bounds.Y+hh.Bounds.Height/2); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-opened:
				if !strings.HasPrefix(got, root) {
					t.Fatalf("打开的目录 %s 不在数据根下", got)
				}
			case <-time.After(time.Second):
				t.Fatal("点了打开但回调没收到路径")
			}
			break
		}
	}
	if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
		if err := s.Screenshot(filepath.Join(dir, "gx-storage-tree.png")); err != nil {
			t.Fatal(err)
		}
	}
}

func findLabelHit(frame app.Snapshot, label string) *gfx.Hit {
	for i := range frame.Hits {
		if frame.Hits[i].Label == label {
			return &frame.Hits[i]
		}
	}
	return nil
}
