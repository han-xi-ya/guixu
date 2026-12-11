package main

import (
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/spec"
	product "guixu/internal/ui"
)

// TestReadmeScreenshots 产 README 配图：浅色主题、1280×800，
// 四张主界面（工作台 / 托管软件 / 网络工具 / 设置）落进 GUIXU_FRAME_DIR。
// 只在更新配图时跑：GUIXU_FRAME_DIR=assets/screenshots go test ./cmd/guixu -run TestReadmeScreenshots
func TestReadmeScreenshots(t *testing.T) {
	dir := os.Getenv("GUIXU_FRAME_DIR")
	if dir == "" {
		t.Skip("未设 GUIXU_FRAME_DIR：README 配图更新时才需要跑")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	t.Setenv("GUIXU_DATA_ROOT", filepath.Join(root, "guixu"))
	a := newAcceptanceApp(t, root, acceptanceWiring{remote: 1, version: true, actions: true, batch: true, importLink: true, panel: true})
	a.settings.Prefs.Theme = product.ThemeLight.String()
	palette := a.shell.Palette()
	a.openSize(1280, 800, newAcceptancePage(a, &palette))
	if err := a.d.ActivateWindow(); err != nil {
		t.Fatal(err)
	}
	shots := []struct{ id, file, tab string }{
		{"home", "gx-workbench.png", "模块目录"},
		{"rufus", "gx-hosted.png", "版本管理"},
		{spec.FeatureLan, "gx-network.png", ""},
		{"settings", "gx-settings.png", ""},
	}
	for _, s := range shots {
		a.seen = map[string]bool{}
		a.enter(s.id)
		a.frame()
		if s.tab != "" {
			a.clickButton(s.tab)
			a.frame()
		}
		if err := a.session.Screenshot(filepath.Join(dir, s.file)); err != nil {
			t.Fatal(err)
		}
	}
}
