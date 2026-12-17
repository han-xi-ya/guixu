package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"guixu/internal/environment/detect"
	"guixu/internal/environment/standalone"
)

func npmFixture(t *testing.T, id string) (npmManager, *npmRuntime, *int) {
	t.Helper()
	rt := npmRuntime{prefix: t.TempDir()}
	writes := 0
	pkg := cliNPMPackage(id)
	dir := filepath.Join(rt.prefix, "node_modules", filepath.FromSlash(pkg))
	shim := filepath.Join(rt.prefix, id+".cmd")
	return npmManager{
		resolve: func(context.Context) (npmRuntime, error) { return rt, nil },
		run: func(_ context.Context, r npmRuntime, args ...string) (string, error) {
			if args[0] == "view" {
				return "2.2.0", nil
			}
			writes++
			if !strings.Contains(strings.Join(args, "\n"), "--prefix="+r.prefix) || !strings.HasPrefix(args[1], pkg) {
				return "", fmt.Errorf("wrong npm target: %v", args)
			}
			if args[0] == "uninstall" {
				if err := os.Remove(shim); err != nil {
					return "", err
				}
				return "", os.RemoveAll(dir)
			}
			if err := os.MkdirAll(dir, 0755); err != nil {
				return "", err
			}
			if err := os.WriteFile(shim, []byte(`node "%~dp0\node_modules\`+filepath.FromSlash(pkg)+`\cli.js" %*`), 0600); err != nil {
				return "", err
			}
			return "", os.WriteFile(filepath.Join(dir, "package.json"), []byte(fmt.Sprintf(`{"name":%q,"version":%q}`, pkg, strings.TrimPrefix(args[1], pkg+"@"))), 0600)
		},
	}, &rt, &writes
}

func TestEnvironmentNPMOperations(t *testing.T) {
	for _, id := range []string{"claude", "codex", "omp"} {
		t.Run(id, func(t *testing.T) {
			m, rt, writes := npmFixture(t, id)
			currentRun := m.run
			m.run = func(ctx context.Context, r npmRuntime, args ...string) (string, error) {
				if args[0] == "view" && *writes == 0 {
					return "2.0.0", nil
				}
				return currentRun(ctx, r, args...)
			}
			ctx := t.Context()
			perform := func(action standalone.Action, path string) {
				t.Helper()
				p, err := m.preview(ctx, id, action, path)
				if err != nil {
					t.Fatal(err)
				}
				if err = m.apply(ctx, p); err != nil {
					t.Fatal(err)
				}
			}
			perform(standalone.Install, "")
			shim := filepath.Join(rt.prefix, id+".cmd")
			if _, err := m.preview(ctx, id, standalone.Uninstall, filepath.Join(t.TempDir(), id+".cmd")); err == nil {
				t.Fatal("accepted other npm prefix")
			}
			p, err := m.preview(ctx, id, standalone.Upgrade, shim)
			if err != nil {
				t.Fatal(err)
			}
			prefix := rt.prefix
			rt.prefix = t.TempDir()
			if err = m.apply(ctx, p); err == nil || *writes != 1 {
				t.Fatalf("changed prefix wrote files: %v", err)
			}
			rt.prefix = prefix
			perform(standalone.Upgrade, shim)
			binary := filepath.Join(prefix, id+".exe")
			if err := os.WriteFile(binary, []byte("standalone"), 0600); err != nil {
				t.Fatal(err)
			}
			perform(standalone.Uninstall, shim)
			if b, err := os.ReadFile(binary); err != nil || string(b) != "standalone" || *writes != 3 {
				t.Fatalf("unexpected result: %q %v writes=%d", b, err, *writes)
			}
			if _, err := m.preview(ctx, id, standalone.Install, ""); err == nil {
				t.Fatal("install ignored conflicting standalone binary in npm prefix")
			}
		})
	}
}

func TestEnvironmentNPMConfirmation(t *testing.T) {
	inv := new(app.Invalidator)
	m, rt, writes := npmFixture(t, "codex")
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("PATH", "")
	t.Setenv("NPM_CONFIG_PREFIX", rt.prefix)
	s := &cliPageFixture{dir: t.TempDir()}
	view := aiCLIView(inv, func(_ context.Context, id string) (detect.ToolInfo, error) {
		return detect.ToolInfo{Name: id, Status: detect.StatusMissing}, nil
	}, environmentLinks{}, s, m, nil)
	session, err := headless.Open(ui.Configure(ui.NewPage(ui.PageConfig{Invalidator: inv, View: view}), app.Config{Width: 850, Height: 800}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	f := envFrame{t: t, d: session.Driver()}
	f.click("Codex")
	f.click("通过 npm 安装")
	f.see("确认 npm 安装")
	f.see("全局目录")
	if *writes != 0 {
		t.Fatal("wrote before confirmation")
	}
	if out := os.Getenv("GUIXU_FRAME_DIR"); out != "" {
		if err := session.Screenshot(filepath.Join(out, "gx-npm-confirm.png")); err != nil {
			t.Fatal(err)
		}
	}
	f.click("确认 npm 安装")
	f.see("npm 安装完成")
	f.click("卸载 npm 副本")
	f.see("确认 npm 卸载")
	f.click("确认 npm 卸载")
	f.see("npm 卸载完成")
	f.see("通过 npm 安装")
}
