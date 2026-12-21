package main

import (
	"fmt"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"guixu/internal/spec"
	gxui "guixu/internal/ui"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAddedSoftwarePages(t *testing.T) {
	appdataDir := t.TempDir()
	t.Setenv("APPDATA", appdataDir)
	t.Setenv("GUIXU_DATA_ROOT", filepath.Join(appdataDir, "guixu"))
	for _, width := range []int{400, 840} {
		inv := new(app.Invalidator)
		pages := append(windowsPackagePages(inv), installerPages(inv)...)
		pages = append(pages, archivePages(gxui.NewModel(), inv)...)
		pages = append(pages, softwarePage{id: "frpc", title: "frpc", view: frpcPage(t.Context(), inv, t.TempDir())})
		ids := map[string]bool{}
		for _, p := range pages {
			// 已登记为 Hidden 的功能页（如 frpc）不在托管导航里，专属页照常测；
			// 只拦与可见托管目录重名的页。
			if s, exists := spec.Get(p.id); (exists && !s.Hidden) || ids[p.id] {
				t.Fatalf("重复目录 %s", p.id)
			}
			ids[p.id] = true
			t.Run(fmt.Sprintf("%s-%d", p.id, width), func(t *testing.T) {
				page := ui.NewPage(ui.PageConfig{Invalidator: inv, View: p.view})
				session, err := headless.Open(ui.Configure(page, app.Config{Width: width, Height: 600}), nil, headless.Options{})
				if err != nil {
					t.Fatal(err)
				}
				defer session.Close()
				d := session.Driver()
				if err := d.Paint(); err != nil {
					t.Fatal(err)
				}
				frame := d.Snapshot()
				var words []string
				for _, l := range frame.Labels {
					words = append(words, l.Value)
				}
				for _, h := range frame.Hits {
					words = append(words, h.Label)
					if h.Label != "" && (h.Bounds.X < -1 || h.Bounds.X+h.Bounds.Width > float32(width)+1) {
						t.Fatalf("%s 横向越界：%v", h.Label, h.Bounds)
					}
				}
				// 管理外壳页把版本内容放进右上角标签，切过去才画；归档面板仍是单页长文。
				want, onVersions := []string{"本地应用", "重新检测"}, []string{"上游发布", "官方发布页"}
				switch p.id {
				case "frpc":
					want = []string{"穿透项目", "项目列表", "新建项目", "从本机 TOML 导入"}
					onVersions = []string{"版本托管", "远程可用版本", "正在获取版本…", "手输标签兜底", "下载并校验官方版本"}
				case "nanazip":
					want = []string{"当前用户", "重新检测", "卸载"}
					onVersions = []string{"本地安装包缓存", "官方稳定版", "正在获取官方稳定版列表"}
				case "eartrumpet":
					want = []string{"当前用户", "重新检测"}
					onVersions = []string{"已安装版本", "检查官方直装版本", "官方安装渠道"}
				}
				for _, word := range append(want, p.title) {
					if !strings.Contains(strings.Join(words, "\n"), word) {
						t.Fatalf("控制台标签缺少 %s：%v", word, words)
					}
				}
				if len(onVersions) == 0 {
					if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
						if err := session.Screenshot(filepath.Join(dir, fmt.Sprintf("%s-%d.png", p.id, width))); err != nil {
							t.Fatal(err)
						}
					}
					return
				}
				var target *gfx.Hit
				for i, h := range frame.Hits {
					if h.Label == "版本管理" {
						target = &frame.Hits[i]
					}
				}
				if target == nil {
					t.Fatalf("没有右上角版本管理标签：%v", words)
				}
				if err := d.Click(target.Bounds.X+target.Bounds.Width/2, target.Bounds.Y+target.Bounds.Height/2); err != nil {
					t.Fatal(err)
				}
				if err := d.Paint(); err != nil {
					t.Fatal(err)
				}
				after := d.Snapshot()
				for _, l := range after.Labels {
					words = append(words, l.Value)
				}
				for _, h := range after.Hits {
					words = append(words, h.Label)
					if h.Label == "获取稳定版列表" {
						t.Fatalf("进标签仍要手点获取版本：%v", h)
					}
					if h.Label != "" && (h.Bounds.X < -1 || h.Bounds.X+h.Bounds.Width > float32(width)+1) {
						t.Fatalf("%s 横向越界：%v", h.Label, h.Bounds)
					}
				}
				for _, word := range onVersions {
					if !strings.Contains(strings.Join(words, "\n"), word) {
						t.Fatalf("版本管理标签缺少 %s：%v", word, words)
					}
				}
				if p.id == "recordly" || p.id == "douzy" {
					joined := strings.Join(words, "\n")
					if !strings.Contains(joined, "检测中") && !strings.Contains(joined, "本机已安装") && !strings.Contains(joined, "未检测到") {
						t.Fatalf("安装状态缺少徽标：%v", words)
					}
				}
				if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
					if err := session.Screenshot(filepath.Join(dir, fmt.Sprintf("%s-%d.png", p.id, width))); err != nil {
						t.Fatal(err)
					}
				}
			})
		}
		for _, id := range strings.Fields("guoheview keyviz mangodisk nanazip quicklook translucenttb piik dbx gonavi heukms rufus bili23 douzy piclite recordly eartrumpet") {
			if _, ok := spec.Get(id); !ok && !ids[id] {
				t.Errorf("无管理入口 %s", id)
			}
		}
	}
}
