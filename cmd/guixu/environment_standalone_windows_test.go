package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"guixu/internal/artifact"
	"guixu/internal/environment/detect"
	"guixu/internal/environment/standalone"
)

type cliPageFixture struct {
	dir       string
	installed standalone.Installed
	applied   chan standalone.Action
}

func (s *cliPageFixture) Inspect(string) (standalone.Installed, error) { return s.installed, nil }
func (s *cliPageFixture) Launch(string) error                          { return nil }
func (s *cliPageFixture) Preview(_ context.Context, id string, act standalone.Action) (standalone.Plan, error) {
	tool, _ := standalone.Lookup(id)
	version := "2.1.1"
	if act == standalone.Upgrade {
		version = "2.2.0"
	}
	return standalone.Plan{Tool: tool, Action: act, Current: s.installed, Target: standalone.Release{Version: version,
		Asset: artifact.Asset{Size: 100}}, Dir: s.dir}, nil
}
func (s *cliPageFixture) Apply(_ context.Context, p standalone.Plan, _ func(int64, int64)) error {
	if p.Action == standalone.Uninstall {
		s.installed = standalone.Installed{}
	} else {
		s.installed = standalone.Installed{Path: filepath.Join(p.Dir, "claude.exe"), Version: p.Target.Version}
	}
	s.applied <- p.Action
	return nil
}

func TestEnvironmentStandaloneLifecycle(t *testing.T) {
	inv := new(app.Invalidator)
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	t.Setenv("USERPROFILE", root)
	t.Setenv("NPM_CONFIG_PREFIX", "")
	t.Setenv("PATH", "")
	npm := filepath.Join(root, "npm", "claude.cmd")
	native := filepath.Join(root, ".local", "bin", "claude.exe")
	for name, contents := range map[string]string{
		npm: `node "%~dp0\node_modules\@anthropic-ai\claude-code\cli.js" %*`,
		filepath.Join(root, "npm", "node_modules", "@anthropic-ai", "claude-code", "package.json"): `{"name":"@anthropic-ai/claude-code","version":"2.0.0"}`,
		native: "external binary",
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ path, first, second string }{
		{npm, cliNpm, cliBinary},
		{native, cliBinary, cliNpm},
		{filepath.Join(root, "unknown", "claude.exe"), cliUnknown, cliNpm},
	} {
		found := cliOrigins("claude", tc.path, "")
		if len(found) < 2 || found[0].kind != tc.first || !found[0].current || found[1].kind != tc.second || found[1].current {
			t.Fatalf("%s 的实际安装来源和当前命令不符：%+v", tc.path, found)
		}
	}
	s := &cliPageFixture{dir: `C:\归墟\standalone\claude`, applied: make(chan standalone.Action, 3)}
	opened := make(chan string, 1)
	view := aiCLIView(inv, func(_ context.Context, id string) (detect.ToolInfo, error) {
		return detect.ToolInfo{Name: id, Display: "Claude Code", Version: "2.0.0", Path: npm, Status: detect.StatusInstalled}, nil
	}, environmentLinks{inTerminal: func(id, _ string) { opened <- id }}, s, nil, nil)
	page := ui.NewPage(ui.PageConfig{Invalidator: inv, View: view})
	session, err := headless.Open(ui.Configure(page, app.Config{Width: 680, Height: 760}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	f := envFrame{t: t, d: session.Driver()}
	f.click("Claude Code")
	f.see("npm 安装 · 当前命令")
	f.see("独立二进制\n")
	f.hide("独立二进制 · 归墟管理")
	f.click("另装独立二进制")
	f.see("确认安装")
	f.see("不会修改 PATH")
	select {
	case got := <-s.applied:
		t.Fatalf("确认前已经执行 %s", got)
	default:
	}
	if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
		if err := session.Screenshot(filepath.Join(dir, "gx-ai-standalone-preview.png")); err != nil {
			t.Fatal(err)
		}
	}
	f.click("确认安装")
	f.see("独立二进制 · 归墟管理 · 2.1.1")
	f.click("在内置终端打开")
	f.labels()
	select {
	case id := <-opened:
		if id != "claude" {
			t.Fatalf("打开了错误的工具：%s", id)
		}
	default:
		t.Fatal("未请求在内置终端打开独立版")
	}
	f.see("npm 安装 · 当前命令")
	f.click("检查独立版更新")
	f.see("2.1.1 → 2.2.0")
	f.click("确认升级")
	f.see("独立二进制 · 归墟管理 · 2.2.0")
	f.click("卸载独立版")
	f.see("只删除归墟管理的这份")
	f.click("确认卸载")
	f.see("已卸载归墟管理的二进制")
	f.see("npm 安装 · 当前命令")
	f.see("独立二进制\n")
	f.hide("独立二进制 · 归墟管理")
	f.see("在内置终端打开") // The external installation remains usable.
	if data, err := os.ReadFile(native); err != nil || string(data) != "external binary" {
		t.Fatalf("外部独立二进制被修改：%q %v", data, err)
	}
	f.click("复制路径")
	if got := f.d.Clipboard(); got != npm {
		t.Fatalf("卸载后仍应能复制外部命令路径，实得 %q", got)
	}
	for _, want := range []standalone.Action{standalone.Install, standalone.Upgrade, standalone.Uninstall} {
		select {
		case got := <-s.applied:
			if got != want {
				t.Fatalf("执行动作 %s，预期 %s", got, want)
			}
		default:
			t.Fatalf("未执行 %s", want)
		}
	}
}
