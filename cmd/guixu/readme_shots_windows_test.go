package main

import (
	"os"
	"path/filepath"
	"testing"

	product "guixu/internal/ui"
)

// TestReadmeScreenshots 以浅色主题、1280×800 重拍 README 的工作台配图。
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
	a := newAcceptanceApp(t, root, acceptanceWiring{})
	a.settings.Prefs.Theme = product.ThemeLight.String()
	palette := a.shell.Palette()
	a.openSize(1280, 800, newAcceptancePage(a, &palette))
	if err := a.d.ActivateWindow(); err != nil {
		t.Fatal(err)
	}
	a.enter("home")
	a.clickButton("模块目录")
	if err := a.session.Screenshot(filepath.Join(dir, "gx-workbench.png")); err != nil {
		t.Fatal(err)
	}
}
