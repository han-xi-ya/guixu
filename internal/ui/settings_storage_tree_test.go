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
	mk("data/piik/client.json", "{}")
	mk("data/wechat/photo.jpg", "photo")
	mk("data/fileshare/inbox/upload.txt", "upload")
	mk("data/motty/config.db", "fixture")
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
		"data\\",
		"个文件", // 数量色块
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
	for _, name := range []string{"piik\\", "wechat\\", "fileshare\\", "motty\\"} {
		if strings.Contains(joined, name) {
			t.Fatalf("折叠时不应显示 %s 子目录：\n%s", name, joined)
		}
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
	// 展开 data 不应收起 versions；快传子行的打开按钮必须指向新位置。
	h := findLabelHit(frame, "展开")
	if h == nil {
		t.Fatal("data 行内没有展开钮")
	}
	if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
		t.Fatal(err)
	}
	frame = d.Snapshot()
	var expanded []string
	for _, l := range frame.Labels {
		expanded = append(expanded, l.Value)
	}
	dataJoined := strings.Join(expanded, "\n")
	for _, name := range []string{"keyviz\\", "piik\\", "wechat\\", "fileshare\\"} {
		visualLabel(t, frame, name)
	}
	// motty 已改用软件默认 %APPDATA%\motty（不再声明 SharedProfile），
	// 即便 data\motty 目录还在，也不该再出现在数据树里。
	if strings.Contains(dataJoined, "motty\\") {
		t.Fatalf("motty 已迁出 bundle，不该再出现在 data 树：\n%s", dataJoined)
	}
	row := visualLabel(t, frame, "fileshare\\").Bounds
	for _, hit := range frame.Hits {
		if hit.Label == "打开" && hit.Role == gfx.RoleButton && hit.Bounds.Y < row.Y+row.Height && hit.Bounds.Y+hit.Bounds.Height > row.Y {
			if err := d.Click(hit.Bounds.X+hit.Bounds.Width/2, hit.Bounds.Y+hit.Bounds.Height/2); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	select {
	case got := <-opened:
		if want := filepath.Join(root, "data", "fileshare"); got != want {
			t.Fatalf("打开快传目录：got %q, want %q", got, want)
		}
	case <-time.After(time.Second):
		t.Fatal("快传行没有可用的打开钮")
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
