package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"guixu/internal/environment/detect"
)

// envFrame 驱动一个环境检测页面：see/hide 看屏幕上的文字，find/click 找可点目标。
type envFrame struct {
	t *testing.T
	d *app.Driver
}

func (f envFrame) labels() string {
	f.t.Helper()
	if err := f.d.Paint(); err != nil {
		f.t.Fatal(err)
	}
	var b strings.Builder
	for _, l := range f.d.Snapshot().Labels {
		b.WriteString(l.Value)
		b.WriteByte('\n')
	}
	return b.String()
}

// reveal 把外壳的单一滚动区从顶扫到底找词；命中时视口停在该行，后续点击可直接命中。
func (f envFrame) reveal(word string) bool {
	for range 10 {
		if err := f.d.Scroll(gfx.ScrollEvent{X: 200, Y: 400, DeltaY: -2400, Precise: true}); err != nil {
			break
		}
	}
	prev := ""
	for {
		cur := f.labels()
		if strings.Contains(cur, word) {
			return true
		}
		if cur == prev {
			return false
		}
		prev = cur
		if err := f.d.Scroll(gfx.ScrollEvent{X: 200, Y: 400, DeltaY: 600, Precise: true}); err != nil {
			return strings.Contains(f.labels(), word)
		}
	}
}

func (f envFrame) see(word string) {
	f.t.Helper()
	end := time.Now().Add(2 * time.Second)
	for {
		if f.reveal(word) {
			return
		}
		if time.Now().After(end) {
			f.t.Fatalf("未显示 %q：\n%s", word, f.labels())
		}
		time.Sleep(time.Millisecond)
	}
}

func (f envFrame) hide(word string) {
	f.t.Helper()
	// 整段滚动区扫一遍再断言缺席：滚动区外的内容不算“看不见即没有”。
	for range 10 {
		if err := f.d.Scroll(gfx.ScrollEvent{X: 200, Y: 400, DeltaY: -2400, Precise: true}); err != nil {
			break
		}
	}
	prev := ""
	for {
		cur := f.labels()
		if strings.Contains(cur, word) {
			f.t.Fatalf("不该显示 %q", word)
		}
		if cur == prev {
			return
		}
		prev = cur
		if err := f.d.Scroll(gfx.ScrollEvent{X: 200, Y: 400, DeltaY: 600, Precise: true}); err != nil {
			if strings.Contains(f.labels(), word) {
				f.t.Fatalf("不该显示 %q", word)
			}
			return
		}
	}
}

// find 等到某个可点目标（按钮或可点文字）出现，返回它的中心点；先滚动揭示再取命中区。
func (f envFrame) find(word string) (float32, float32) {
	f.t.Helper()
	end := time.Now().Add(2 * time.Second)
	for {
		if f.reveal(word) {
			if err := f.d.Paint(); err != nil {
				f.t.Fatal(err)
			}
			for _, h := range f.d.Snapshot().Hits {
				if h.Label == word {
					return h.Bounds.X + h.Bounds.Width/2, h.Bounds.Y + h.Bounds.Height/2
				}
			}
		}
		if time.Now().After(end) {
			f.t.Fatalf("没有可点目标 %q", word)
		}
		time.Sleep(time.Millisecond)
	}
}

func (f envFrame) click(word string) {
	f.t.Helper()
	x, y := f.find(word)
	if err := f.d.Click(x, y); err != nil {
		f.t.Fatal(err)
	}
}

func TestEnvironmentRefreshAndSite(t *testing.T) {
	for _, width := range []int{400, 900} {
		inv := new(app.Invalidator)
		r := detect.ToolInfo{Name: "git", Display: "Git", Version: "2.50.0", Path: "C:\\Program Files\\Git\\cmd\\git.exe", Status: detect.StatusInstalled}
		calls := 0
		var queries sync.Mutex
		queryCalls := 0
		openedURL, openedDir := make(chan string, 1), make(chan string, 1)
		navigated := false
		releaseDir := make(chan struct{})
		var releaseOnce sync.Once
		unblockDir := func() { releaseOnce.Do(func() { close(releaseDir) }) }
		defer unblockDir()
		view := environmentView(inv, func(context.Context) []detect.ToolInfo {
			queries.Lock()
			calls++
			v := r
			if calls > 1 {
				v.Version = "2.52.0"
			}
			queries.Unlock()
			return []detect.ToolInfo{v, {Name: "python", Display: "Python", Status: detect.StatusMissing, Hint: "未安装，请到官网安装"}, {Name: "claude", Display: "Claude Code", Status: detect.StatusInstalled}}
		}, func(_ context.Context, name string) (detect.ToolInfo, error) {
			v := r
			if name == "git" {
				v.Version = "2.51.0"
			}
			return v, nil
		}, environmentLinks{
			website: func(s string) error { openedURL <- s; return nil },
			directory: func(s string) error {
				openedDir <- s
				// Model an Explorer handoff that waits while the page must remain paintable.
				select {
				case <-releaseDir:
					return fmt.Errorf("资源管理器未能打开测试目录")
				case <-time.After(2 * time.Second):
					return fmt.Errorf("页面阻塞在目录打开操作中")
				}
			},
		}, func(name string) (string, error) {
			queries.Lock()
			queryCalls++
			again := queryCalls > 1
			queries.Unlock()
			if name != "git" {
				t.Errorf("unexpected query: %s", name)
			}
			if again {
				return "v2.54.0.windows.1", nil
			}
			return "v2.53.0.windows.1", nil
		}, func() { navigated = true })
		page := ui.NewPage(ui.PageConfig{Invalidator: inv, View: view})
		s, e := headless.Open(ui.Configure(page, app.Config{Width: width, Height: 640}), nil, headless.Options{})
		if e != nil {
			t.Fatal(e)
		}
		f := envFrame{t: t, d: s.Driver()}
		func() {
			defer s.Close()
			f.hide("Claude Code")
			f.see("本机已安装 1 / 2 项")
			f.click("前往 AI 命令行")
			if !navigated {
				t.Fatal("环境检查没有转到独立 AI 命令行页面")
			}
			f.see("版本控制")
			f.see("语言与运行时")
			f.see("已安装")
			f.see("未安装")
			f.see("未安装，请到官网安装")
			f.see(r.Path)
			f.see("2.50.0")
			f.see("https://git-scm.com/downloads/win")
			// 首帧检测完成后自动查询官方版本：不点任何按钮就要看到回填结果。
			f.see("v2.53.0.windows.1")
			f.see("与本地版本不同")
			f.see("来源：Git for Windows")
			f.see("查询时间：")
			f.click("重新检测")
			f.see("2.51.0")
			f.click("重新检测全部")
			f.see("2.52.0")
			f.click("https://git-scm.com/downloads/win")
			f.see("已打开官方网站")
			if site := <-openedURL; site != "https://git-scm.com/downloads/win" {
				t.Fatal(site)
			}
			// 重检测不重发官方查询；一轮自动查询只发一次。
			time.Sleep(50 * time.Millisecond)
			queries.Lock()
			got := queryCalls
			queries.Unlock()
			if got != 1 {
				t.Fatalf("自动官方查询应只发一次，实发 %d 次", got)
			}
			// 手动按钮是重试入口：点一次才多发一次，第二次结果版本翻到 2.54。
			f.click("重新查询官方版本")
			f.see("v2.54.0.windows.1")
			queries.Lock()
			got = queryCalls
			queries.Unlock()
			if got != 2 {
				t.Fatalf("手动重查应补发一次，累计 %d 次", got)
			}
			f.see("2.52.0")
			f.click(r.Path)
			f.see("2.52.0")
			if dir := <-openedDir; dir != filepath.Dir(r.Path) {
				t.Fatalf("打开路径 = %q", dir)
			}
			unblockDir()
			f.see("资源管理器未能打开测试目录")
			f.click("未安装 1")
			f.hide(r.Path)
			f.see("未安装，请到官网安装")
			f.click("全部 2")
			f.see(r.Path)
			if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
				if err := s.Screenshot(filepath.Join(dir, fmt.Sprintf("envcheck-%d.png", width))); err != nil {
					t.Fatal(err)
				}
			}
		}()
	}
}

// TestEnvironmentAutoReleaseQuery 验证首帧自动查询官方版本：
// 失败行按「查询失败」口径显示且不会自动重发，手动「重新查询官方版本」是重试入口。
func TestEnvironmentAutoReleaseQuery(t *testing.T) {
	inv := new(app.Invalidator)
	var mu sync.Mutex
	fails := true
	queryCalls := 0
	view := environmentView(inv, func(context.Context) []detect.ToolInfo {
		return []detect.ToolInfo{{Name: "git", Display: "Git", Version: "2.53.0", Status: detect.StatusInstalled}}
	}, nil, environmentLinks{}, func(name string) (string, error) {
		mu.Lock()
		queryCalls++
		bad := fails
		mu.Unlock()
		if name != "git" {
			t.Errorf("unexpected query: %s", name)
		}
		if bad {
			return "", fmt.Errorf("模拟断网")
		}
		return "v2.53.0.windows.1", nil
	}, nil)
	page := ui.NewPage(ui.PageConfig{Invalidator: inv, View: view})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 900, Height: 640}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	f := envFrame{t: t, d: s.Driver()}
	// 没有任何点击，失败结果也应自动回填。
	f.see("官方版本查询失败：模拟断网")
	f.see("来源：Git for Windows")
	f.hide("v2.53.0.windows.1")
	f.hide("尚未查询")
	// 自动一轮只发一次；多给几帧时间确认没有重发。
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	got := queryCalls
	mu.Unlock()
	if got != 1 {
		t.Fatalf("自动查询应只发一次，实发 %d 次", got)
	}
	// 手动重试成功：失败行翻转为版本与「已是官方最新」。
	mu.Lock()
	fails = false
	mu.Unlock()
	f.click("重新查询官方版本")
	f.see("v2.53.0.windows.1")
	f.see("已是官方最新")
	f.hide("官方版本查询失败")
}

func TestEnvironmentDetectingBadge(t *testing.T) {
	inv := new(app.Invalidator)
	gate := make(chan struct{})
	first := true
	view := environmentView(inv, func(context.Context) []detect.ToolInfo {
		return []detect.ToolInfo{{Name: "git", Display: "Git", Version: "2.50.0", Status: detect.StatusInstalled}}
	}, func(context.Context, string) (detect.ToolInfo, error) {
		if first {
			first = false
			<-gate
		}
		return detect.ToolInfo{Name: "git", Display: "Git", Version: "2.51.0", Status: detect.StatusInstalled}, nil
	}, environmentLinks{}, nil, nil)
	page := ui.NewPage(ui.PageConfig{Invalidator: inv, View: view})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 900, Height: 640}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	f := envFrame{t: t, d: s.Driver()}
	f.see("已安装")
	f.click("重新检测")
	f.see("检测中…")
	f.see("正在检测本机工具…")
	close(gate)
	f.see("2.51.0")
	f.see("Git 检测完成")
}

func TestEnvironmentStatusBadgesAndGroups(t *testing.T) {
	inv := new(app.Invalidator)
	rows := []detect.ToolInfo{
		{Name: "git", Display: "Git", Version: "2.50.0", Status: detect.StatusInstalled},
		{Name: "go", Display: "Go", Status: detect.StatusMissing},
		{Name: "java", Display: "Java (JRE/JDK)", Path: "C:\\jdk\\bin\\java.exe", Status: detect.StatusError, Hint: "版本输出无法识别: garbage"},
		{Name: "turbo", Display: "Turborepo", Path: "C:\\tools\\turbo.exe", Status: detect.StatusStoreStub, Hint: "检测到 Microsoft Store 存根"},
	}
	view := environmentView(inv, func(context.Context) []detect.ToolInfo { return rows }, nil, environmentLinks{}, nil, nil)
	page := ui.NewPage(ui.PageConfig{Invalidator: inv, View: view})
	// 视口高一些，让四张卡片都在屏上，hide 断言才是「被筛掉」而不是「滚出画面」。
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 800, Height: 1400}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	f := envFrame{t: t, d: s.Driver()}
	f.see("本机已安装 1 / 4 项")
	f.see("1 / 1") // 版本控制：只有 Git，且已安装
	f.see("0 / 2") // 语言与运行时：go 与 java 都不健康
	f.see("0 / 1") // 其他：没分组的 turbo 落在末尾
	f.see("检测失败")
	f.see("版本输出无法识别: garbage")
	f.see("商店存根")
	f.see("检测到 Microsoft Store 存根")
	f.click("异常 2")
	f.see("检测到 Microsoft Store 存根")
	f.hide("https://git-scm.com/downloads/win")
	f.click("全部 4")
	f.see("https://git-scm.com/downloads/win")
}

func TestEnvironmentReleaseVerdict(t *testing.T) {
	for _, tc := range []struct {
		local, release, want string
		tone                 envTone
	}{
		{"2.52.0", "v2.53.0.windows.1", "与本地版本不同", envToneWarn},
		{"1.23.4", "go1.23.4", "已是官方最新", envToneOK},
		{"22.1.0", "v22.1.0", "已是官方最新", envToneOK},
		{"", "v22.1.0", "", envToneMuted},
		{"2.52.0", "", "", envToneMuted},
	} {
		if got, tone := envReleaseVerdict(tc.local, tc.release); got != tc.want || tone != tc.tone {
			t.Errorf("envReleaseVerdict(%q, %q) = %q/%v, want %q/%v", tc.local, tc.release, got, tone, tc.want, tc.tone)
		}
	}
}

func TestEnvironmentManualUpgradeAdvice(t *testing.T) {
	for _, tc := range []struct {
		name, command, source string
		status                detect.Status
	}{
		{"npm", "npm install --global npm@latest", "全局目录", detect.StatusMissing},
		{"pnpm", "pnpm self-update", "Corepack", detect.StatusInstalled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inv := new(app.Invalidator)
			view := environmentView(inv, func(context.Context) []detect.ToolInfo {
				return []detect.ToolInfo{{Name: tc.name, Display: tc.name, Status: tc.status}}
			}, nil, environmentLinks{}, nil, nil)
			page := ui.NewPage(ui.PageConfig{Invalidator: inv, View: view})
			s, err := headless.Open(ui.Configure(page, app.Config{Width: 800, Height: 800}), nil, headless.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			f := envFrame{t: t, d: s.Driver()}
			f.see(tc.name)
			f.hide(tc.command)
			f.click("手动升级参考")
			deadline := time.Now().Add(2 * time.Second)
			for {
				if err := f.d.Paint(); err != nil {
					t.Fatal(err)
				}
				var labels strings.Builder
				for _, l := range f.d.Snapshot().Labels {
					labels.WriteString(l.Value)
				}
				screen := labels.String()
				if strings.Contains(screen, tc.command) {
					for _, want := range []string{tc.source, "不执行", "复制升级命令"} {
						if !strings.Contains(screen, want) {
							t.Fatalf("缺少 %q: %s", want, screen)
						}
					}
					if strings.Contains(screen, "仅供安装后参考") != (tc.status != detect.StatusInstalled) {
						t.Fatalf("工具状态与提示不符: %s", screen)
					}
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("未显示升级指南: %s", screen)
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
}
