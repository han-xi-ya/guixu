package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"guixu/internal/environment/detect"
)

func TestEnvironmentAIDataDirectoryIntegration(t *testing.T) {
	for _, tc := range []struct {
		id, display, homeEnv, child, cleanup string
	}{
		{"claude", "Claude Code", "CLAUDE_CONFIG_DIR", "projects", "debug"},
		{"codex", "Codex", "CODEX_HOME", "sessions", "log"},
		{"omp", "Oh My Pi", "PI_CODING_AGENT_DIR", "sessions", "cache"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("USERPROFILE", home)
			for _, name := range []string{"PI_CONFIG_DIR", "OMP_PROFILE", "PI_PROFILE", "PI_CODING_AGENT_DIR", "CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
				t.Setenv(name, "")
			}
			root := filepath.Join(home, "custom-ai-data")
			t.Setenv(tc.homeEnv, root)
			sessions := filepath.Join(root, tc.child)
			if err := os.MkdirAll(sessions, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(sessions, "fixture.jsonl"), []byte("private fixture content"), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.id == "omp" {
				for _, name := range []string{"cache", "memories", "skills", "blobs"} {
					if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
						t.Fatal(err)
					}
				}
				for _, name := range []string{"config.yml", "config.yaml", "mcp.json", ".mcp.json", "AGENTS.md"} {
					if err := os.WriteFile(filepath.Join(root, name), nil, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			cleanup := filepath.Join(root, tc.cleanup)
			if err := os.MkdirAll(cleanup, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(cleanup, "old.log"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			inv := new(app.Invalidator)
			opened := make(chan string, 1)
			links := environmentLinks{directory: func(path string) error { opened <- path; return nil }}
			view := aiCLIView(inv, func(_ context.Context, id string) (detect.ToolInfo, error) {
				return detect.ToolInfo{Name: id, Status: detect.StatusMissing}, nil
			}, links, nil, nil, nil)
			width, height := 840, 720
			if tc.id == "omp" {
				width, height = 400, 520
			}
			page := ui.NewPage(ui.PageConfig{Invalidator: inv, EllipsisTooltips: true, View: view})
			session, err := headless.Open(ui.Configure(page, app.Config{Width: width, Height: height}), nil, headless.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			f := envFrame{t: t, d: session.Driver()}
			if tc.id != "omp" {
				f.click(tc.display)
			}
			f.click("打开目录")
			f.see("23 B")
			f.see("1 个文件")
			select {
			case got := <-opened:
				if got != root && got != sessions {
					t.Fatalf("打开的不是 %s 的数据目录：%q", tc.display, got)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("点击后没有请求打开数据目录")
			}
			f.hide("private fixture content")
			f.see(tc.child + `\`)
			f.see("└─")
			f.see(tc.cleanup + `\`)
			f.see("推荐清理")
			f.click("收起")
			f.hide(tc.child + `\`)
			f.click("展开")
			f.see(tc.child + `\`)
			f.see("安装管理")
			if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
				if err := session.Screenshot(filepath.Join(dir, fmt.Sprintf("gx-ai-data-%s-%d.png", tc.id, width))); err != nil {
					t.Fatal(err)
				}
			}
			if tc.id == "omp" {
				before := aiDataTabBounds(t, f)
				for range 3 {
					if err := f.d.Scroll(gfx.ScrollEvent{X: 200, Y: 400, DeltaY: 1200, Precise: true}); err != nil {
						t.Fatal(err)
					}
				}
				after := aiDataTabBounds(t, f)
				if before != after || strings.Contains(f.labels(), "安装管理") {
					t.Fatal("正文下滚时，标签没有固定在顶部或正文未滚动")
				}
				if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
					if err := session.Screenshot(filepath.Join(dir, "gx-ai-data-omp-scrolled.png")); err != nil {
						t.Fatal(err)
					}
				}
				clickTab := func(bounds gfx.Rect) {
					t.Helper()
					if err := f.d.Click(bounds.X+bounds.Width/2, bounds.Y+bounds.Height/2); err != nil {
						t.Fatal(err)
					}
				}
				clickTab(after[1])
				f.see("未找到此工具已知的数据目录或文件")
				if err := os.WriteFile(filepath.Join(sessions, "fixture.jsonl"), []byte("updated"), 0600); err != nil {
					t.Fatal(err)
				}
				clickTab(after[0])
				f.see("7 B")
			}
		})
	}
}

func aiDataTabBounds(t *testing.T, f envFrame) [3]gfx.Rect {
	t.Helper()
	f.labels()
	var tabs [3]gfx.Rect
	for _, h := range f.d.Snapshot().Hits {
		if h.Role != gfx.RoleTab {
			continue
		}
		switch h.Label {
		case "Oh My Pi":
			tabs[0] = h.Bounds
		case "Claude Code":
			tabs[1] = h.Bounds
		case "Codex":
			tabs[2] = h.Bounds
		}
	}
	if tabs[0].Width == 0 || tabs[1].X <= tabs[0].X || tabs[2].X <= tabs[1].X {
		t.Fatalf("工具标签未按 omp、Claude Code、Codex 排列：%v", tabs)
	}
	return tabs
}
