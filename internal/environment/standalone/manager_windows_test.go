package standalone

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"guixu/internal/artifact"
)

func cliPayload(t *testing.T, tool Tool, version string) []byte {
	t.Helper()
	if tool.ID != "codex" {
		return []byte(version)
	}
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, n := range append(slices.Clone(tool.required), tool.Exe) {
		s := version
		if n == "codex-package.json" {
			s = "{}"
		}
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0644, Size: int64(len(s))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestStandaloneLifecycle(t *testing.T) {
	for _, tool := range tools {
		t.Run(tool.ID, func(t *testing.T) {
			root := t.TempDir()
			ctx := t.Context()
			const old, next = "20.1.0", "20.2.0"
			payloads := map[string][]byte{old: cliPayload(t, tool, old), next: cliPayload(t, tool, next)}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write(payloads[strings.TrimPrefix(r.URL.Path, "/")])
			}))
			defer server.Close()
			m := New(root)
			m.http = server.Client()
			version := old
			m.resolve = func(context.Context, *http.Client, Tool, string) (Release, error) {
				b := payloads[version]
				return Release{version, artifact.Asset{URL: server.URL + "/" + version, Size: int64(len(b)), Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(b))}}, nil
			}
			m.check = func(_ context.Context, tool Tool, dir, want string) error {
				b, err := os.ReadFile(filepath.Join(dir, tool.Exe))
				if err != nil || string(b) != want {
					return fmt.Errorf("下载的程序不正确：%q %v", b, err)
				}
				return nil
			}
			external := filepath.Join(root, tool.ID+".exe")
			if err := os.WriteFile(external, []byte("external"), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
			pathBefore := os.Getenv("PATH")
			plan := func(act Action) Plan {
				t.Helper()
				p, err := m.Preview(ctx, tool.ID, act)
				if err != nil {
					t.Fatal(err)
				}
				return p
			}
			check := func(want string) {
				t.Helper()
				got, err := m.Inspect(tool.ID)
				if err != nil || got.Version != want {
					t.Fatalf("已安装版本 = %+v %v；预期 %q", got, err, want)
				}
				if want != "" {
					b, err := os.ReadFile(got.Path)
					if err != nil || string(b) != want {
						t.Fatalf("实际安装文件 = %q %v", b, err)
					}
				}
			}
			check("")
			apply := func(p Plan) {
				t.Helper()
				if err := m.Apply(ctx, p, nil); err != nil {
					t.Fatal(err)
				}
			}
			install := plan(Install)
			apply(install)
			check(old)
			wantExe := filepath.Join(install.Dir, tool.Exe)
			if err := m.WithLaunchCommand(tool.ID, func(exe string, env []string) error {
				if !strings.EqualFold(exe, wantExe) || strings.EqualFold(exe, external) {
					return fmt.Errorf("启动路径 %q，预期 %q", exe, wantExe)
				}
				if tool.ID == "claude" && !slices.Contains(env, "DISABLE_UPDATES=1") {
					return errors.New("缺少独立版运行环境")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			version = next
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			if err := m.Apply(cancelled, plan(Upgrade), nil); !errors.Is(err, context.Canceled) {
				t.Fatalf("取消升级未生效：%v", err)
			}
			check(old)
			upgrade := plan(Upgrade)
			bad := upgrade
			bad.Target.Asset.Digest = "sha256:" + strings.Repeat("0", 64)
			if err := m.Apply(ctx, bad, nil); !errors.Is(err, artifact.ErrDigestMismatch) {
				t.Fatalf("坏摘要未拒绝：%v", err)
			}
			check(old)
			stale := plan(Uninstall)
			apply(upgrade)
			check(next)
			if err := m.Apply(ctx, stale, nil); err == nil {
				t.Fatal("旧确认不能卸载新版")
			}
			remove := plan(Uninstall)
			idle := m.idle
			busy := errors.New("使用中的独立版")
			m.idle = func(string, []string) error { return busy }
			if err := m.Apply(ctx, remove, nil); !errors.Is(err, busy) {
				t.Fatalf("运行中的版本不应卸载：%v", err)
			}
			m.idle = idle
			check(next)
			extra := filepath.Join(remove.Dir, "user-owned.txt")
			if err := os.WriteFile(extra, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := m.Apply(ctx, remove, nil); err == nil {
				t.Fatal("卸载应保护非安装文件")
			}
			if b, err := os.ReadFile(extra); err != nil || string(b) != "keep" {
				t.Fatal("自有文件被误删")
			}
			if err := os.Remove(extra); err != nil {
				t.Fatal(err)
			}
			apply(remove)
			check("")
			if b, err := os.ReadFile(external); err != nil || string(b) != "external" || os.Getenv("PATH") != pathBefore {
				t.Fatal("外部安装或 PATH 被修改")
			}
			for _, glob := range []string{remove.Dir + ".tmp-*", remove.Dir + ".previous"} {
				if files, err := filepath.Glob(glob); err != nil || len(files) > 0 {
					t.Fatalf("落位残留：%v %v", files, err)
				}
			}
		})
	}
}
