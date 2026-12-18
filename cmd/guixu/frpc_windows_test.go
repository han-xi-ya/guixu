package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"guixu/internal/artifact"
)

func TestFrpcOfficialFixture(t *testing.T) {
	var archive bytes.Buffer
	z := zip.NewWriter(&archive)
	for _, name := range []string{"frp_1.2.3_windows_amd64/frpc.exe", "frp_1.2.3_windows_amd64/frps.exe", "../escape"} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprint(w, "inert local fixture")
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(archive.Bytes()))
	asset := artifact.Asset{
		Name:   "frp_1.2.3_windows_amd64.zip",
		Size:   int64(archive.Len()),
		Digest: "sha256:" + digest,
		URL:    "https://github.com/fatedier/frp/releases/download/v1.2.3/frp_1.2.3_windows_amd64.zip",
	}
	// fetch 桩模拟 artifact 取数面的判卷：摘要对不上就不落字节。
	fetch := func(_ context.Context, a artifact.Asset, wantHex, dst string, report func(int64, int64)) error {
		if !strings.EqualFold(wantHex, digest) {
			return fmt.Errorf("下载内容与官方摘要不符")
		}
		if err := os.WriteFile(dst, archive.Bytes(), 0o600); err != nil {
			return err
		}
		report(int64(archive.Len()), a.Size)
		return nil
	}
	var done, total int64
	report := func(n, t int64) { done, total = n, t }
	store := frpcStore{filepath.Join(t.TempDir(), "versions")}
	if err := store.installAsset(context.Background(), "../escape", asset, digest, fetch, report); err == nil {
		t.Fatal("accepted invalid version")
	}
	if err := store.installAsset(context.Background(), "v1.2.3", artifact.Asset{Name: "wrong.zip", Size: asset.Size, URL: asset.URL}, digest, fetch, report); err == nil {
		t.Fatal("accepted mismatched asset")
	}
	if err := store.installAsset(context.Background(), "v1.2.3", asset, digest, fetch, report); err != nil {
		t.Fatal(err)
	}
	if done != int64(archive.Len()) || total != asset.Size {
		t.Fatalf("进度未按字节上报：done=%d total=%d", done, total)
	}
	entries, err := os.ReadDir(filepath.Join(store.root, "v1.2.3"))
	if err != nil || len(entries) != 1 || entries[0].Name() != "frpc.exe" {
		t.Fatal(entries, err)
	}
	if err := store.installAsset(context.Background(), "v1.2.3", asset, digest, fetch, report); err == nil || !strings.Contains(err.Error(), "已在本地") {
		t.Fatalf("重复安装必须被拒：%v", err)
	}
	other := frpcStore{filepath.Join(t.TempDir(), "versions")}
	if err := other.installAsset(context.Background(), "v1.2.3", asset, strings.Repeat("0", 64), fetch, report); err == nil {
		t.Fatal("accepted corrupt release")
	}
	if leftovers, _ := os.ReadDir(other.root); len(leftovers) != 0 {
		t.Fatalf("失败下载留下残骸：%v", leftovers)
	}
	// 手输标签档：tags API 核验 → 与列表同一道装修链。
	if err := other.installTag(context.Background(), "v9.9.9", func(_ context.Context, u string) (io.ReadCloser, error) {
		if u != "https://api.github.com/repos/fatedier/frp/releases/tags/v9.9.9" {
			t.Fatalf("unexpected request: %s", u)
		}
		return io.NopCloser(strings.NewReader(`{"tag_name":"v9.9.9","assets":[{"name":"frp_9.9.9_windows_amd64.zip","size":123}]}`)), nil
	}, fetch, report); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("缺官方摘要必须拒装：%v", err)
	}
	if err := other.installTag(context.Background(), "v1.2.3", func(_ context.Context, u string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(fmt.Sprintf(`{"tag_name":"v1.2.3","assets":[%s]}`, `{"name":"frp_1.2.3_windows_amd64.zip","digest":"sha256:`+digest+`","size":`+fmt.Sprint(asset.Size)+`,"browser_download_url":"https://github.com/x"}`))), nil
	}, fetch, report); err != nil {
		t.Fatal(err)
	}
	if vs, err := other.versions(); err != nil || len(vs) != 1 || vs[0] != "v1.2.3" {
		t.Fatal(vs, err)
	}
}

func TestFrpcUpstreamList(t *testing.T) {
	sha := "sha256:" + strings.Repeat("a", 64)
	good := func(name string, size int64) artifact.Asset {
		return artifact.Asset{Name: name, Size: size, Digest: sha, URL: "https://github.com/dl/" + name}
	}
	rel := func(tag string, pre bool, assets ...artifact.Asset) artifact.Release {
		return artifact.Release{TagName: tag, Prerelease: pre, Published: "2026-01-02T03:04:05Z", Assets: assets}
	}
	rows := frpcUpstream([]artifact.Release{
		rel("v0.9.3", false, good("frp_0.9.3_windows_amd64.zip", 100)),
		rel("v0.10.0", false, good("frp_0.10.0_windows_amd64.zip", 200)),
		rel("v1.0.0", true, good("frp_1.0.0_windows_amd64.zip", 300)), // 预发布不入围
		rel("v1.1.0", false), // 没有 windows_amd64 归档
		rel("v1.2.0", false, artifact.Asset{Name: "frp_1.2.0_windows_amd64.zip", Size: 400, URL: "u"}), // 无官方摘要
		rel("v1.3.0-beta.1", false, good("frp_1.3.0-beta.1_windows_amd64.zip", 500)),                   // 标签形状不符
	})
	if len(rows) != 2 {
		t.Fatalf("入围名单不符：%+v", rows)
	}
	if rows[0].tag != "v0.10.0" || rows[1].tag != "v0.9.3" {
		t.Fatalf("必须按数值降序（v0.10.0 排在 v0.9.3 前）：%+v", rows)
	}
	if rows[0].date != "2026-01-02" || rows[0].size != 200 || rows[0].digest != strings.Repeat("a", 64) {
		t.Fatalf("行内容不符：%+v", rows[0])
	}
}

// TestFrpcRemoteRowsView 用假行验远程表上屏制式：已装给徽标不给按钮、
// 未装给「下载并校验」，点击回调收到的是那一行的版本。
func TestFrpcRemoteRowsView(t *testing.T) {
	rows := []frpcRelease{
		{tag: "v0.10.0", date: "2026-01-02", size: 20 << 20},
		{tag: "v0.9.3", date: "2025-12-30", size: 19 << 20},
	}
	var got string
	inv := new(app.Invalidator)
	view := func(c ui.C) {
		frpcRemoteRows(c, rows, []string{"v0.9.3"}, false, func(rel frpcRelease) { got = rel.tag })
	}
	p := ui.NewPage(ui.PageConfig{Invalidator: inv, View: view})
	s, err := headless.Open(ui.Configure(p, app.Config{Width: 400, Height: 300}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	f := d.Snapshot()
	var words []string
	for _, l := range f.Labels {
		words = append(words, l.Value)
	}
	joined := strings.Join(words, "\n")
	for _, want := range []string{"v0.10.0", "2026-01-02", "20.00 MiB", "已在本地"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("远程行缺少 %s：%v", want, words)
		}
	}
	var dl []gfx.Hit
	for _, h := range f.Hits {
		if h.Label == "下载并校验" {
			dl = append(dl, h)
		}
	}
	if len(dl) != 1 {
		t.Fatalf("只有未装的一行该有下载按钮：%v", dl)
	}
	if err := d.Click(dl[0].Bounds.X+dl[0].Bounds.Width/2, dl[0].Bounds.Y+dl[0].Bounds.Height/2); err != nil {
		t.Fatal(err)
	}
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if got != "v0.10.0" {
		t.Fatalf("按钮回调拿错了行：%s", got)
	}
}

func TestFrpcVersionsOrder(t *testing.T) {
	store := frpcStore{filepath.Join(t.TempDir(), "versions")}
	for _, name := range []string{"v0.9.0", "v0.10.0", "v1.0.0", "not-a-version"} {
		dir := filepath.Join(store.root, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "frpc.exe"), []byte("inert"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.versions()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "v1.0.0,v0.10.0,v0.9.0" {
		t.Fatalf("本地版本必须数值降序：%v", got)
	}
}

// In the subprocess the test executable behaves like an offline CLI fixture.
// It does not open sockets or read configuration contents.
func init() {
	if os.Getenv("GUIXU_TEST_FRPC_VERIFY") != "1" {
		return
	}
	if len(os.Args) == 4 && os.Args[1] == "verify" && os.Args[2] == "-c" && os.Args[3] == os.Getenv("GUIXU_TEST_FRPC_PATH") {
		os.Exit(0)
	}
	if len(os.Args) == 3 && os.Args[1] == "-c" && os.Args[2] == os.Getenv("GUIXU_TEST_FRPC_PATH") {
		os.Exit(0)
	}
	fmt.Fprint(os.Stderr, "fixture-sensitive-value")
	os.Exit(1)
}
func TestFrpcConfigOffline(t *testing.T) {
	p := filepath.Join(t.TempDir(), "private config.toml")
	if err := os.WriteFile(p, []byte("# fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := frpcConfig(p); err != nil || got != p {
		t.Fatal(got, err)
	}
	for _, bad := range []string{"relative.toml", `\\server\share\c.toml`, p + ".bad"} {
		if _, err := frpcConfig(bad); err == nil {
			t.Fatal("accepted " + bad)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GUIXU_TEST_FRPC_VERIFY", "1")
	t.Setenv("GUIXU_TEST_FRPC_PATH", p)
	if err := frpcVerify(context.Background(), exe, p); err != nil {
		t.Fatal(err)
	}
	cmd, err := frpcStart(context.Background(), context.Background(), exe, p)
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Wait(); err != nil {
		t.Fatal("offline manual launch failed:", err)
	}
	t.Setenv("GUIXU_TEST_FRPC_PATH", "")
	if err := frpcVerify(context.Background(), exe, p); err == nil || strings.Contains(err.Error(), "fixture-sensitive-value") {
		t.Fatal("verification failure not sanitized")
	}
	if cmd, err := frpcStart(context.Background(), context.Background(), exe, p); cmd != nil || err == nil {
		t.Fatal("launched after validation failure")
	}
}
