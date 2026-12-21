package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"guixu/internal/artifact"
	"guixu/internal/ledger"
	"guixu/internal/spec"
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
	store := newFrpcStore(t.TempDir())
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
	entries, err := os.ReadDir(filepath.Join(store.root, "1.2.3"))
	if err != nil || len(entries) != 1 || entries[0].Name() != "frpc.exe" {
		t.Fatal(entries, err)
	}
	// 落位树同一套账：装完必须能在自己的账里查到 fetch 凭据。
	book, err := ledger.ReadOwnLedger(store.dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	rec, ok := book.Entries[spec.AppFrpc].Takeovers["1.2.3"]
	if !ok || rec.Kind != ledger.KindFetch || rec.Tag != "v1.2.3" || rec.ZipSHA256 != digest || rec.ExeSHA256 == "" || rec.Files != 1 {
		t.Fatalf("frpc 落位凭据不符：%+v", rec)
	}
	if err := store.installAsset(context.Background(), "v1.2.3", asset, digest, fetch, report); err == nil || !strings.Contains(err.Error(), "已在本地") {
		t.Fatalf("重复安装必须被拒：%v", err)
	}
	other := newFrpcStore(t.TempDir())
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
	if vs, err := other.versions(); err != nil || len(vs) != 1 || vs[0] != "1.2.3" {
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

// TestFrpcVersionRows 验装配层换算：统一版本表制式的一行映射——归一版本号、
// 官方摘要档、已装/已选/在跑三态、体积实况，组件拿到的全是算好的字。
func TestFrpcVersionRows(t *testing.T) {
	store := newFrpcStore(t.TempDir())
	newest := frpcRelease{tag: "v0.10.0", date: "2026-01-02", size: 20 << 20,
		asset: artifact.Asset{Name: "frp_0.10.0_windows_amd64.zip"}, digest: strings.Repeat("a", 64)}
	older := newest
	older.tag, older.asset.Name = "v0.9.3", "frp_0.9.3_windows_amd64.zip"
	for _, version := range []string{"0.10.0", "0.9.3"} {
		dir := filepath.Join(store.root, version)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "frpc.exe"), []byte("inert"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rows := frpcVersionRows([]frpcRelease{newest, older}, []string{"0.10.0", "0.9.3"}, "0.10.0", map[string]bool{"0.10.0": true}, store)
	if len(rows) != 2 {
		t.Fatalf("行数不符：%+v", rows)
	}
	r := rows[0]
	if r.Version != "0.10.0" || r.Tag != "v0.10.0" || !r.Installed || !r.Active || !r.Running {
		t.Fatalf("已装/已选/在跑映射不符：%+v", r)
	}
	if r.SizeText != "20.00 MiB" || r.DigestText != "官方摘要" || r.DigestHex == "" || r.ArchText != "x64" || r.FormText != "zip" || r.Published != "2026-01-02" {
		t.Fatalf("文字档不符：%+v", r)
	}
	if r.ReleaseURL != "https://github.com/fatedier/frp/releases/tag/v0.10.0" || r.InstallSizeText != "5 B" {
		t.Fatalf("发布链接/占用档不符：%+v", r)
	}
	if !rows[1].Installed || rows[1].Active || rows[1].Running {
		t.Fatalf("未选行被连带点亮：%+v", rows[1])
	}
}

// TestFrpcTemplateConfig 钉住配置自家位置：默认路径在数据根 data/frpc 下
// （不预设 C 盘）；模板只在缺席时生成，已有配置一个字节不碰；生成的文件过校验闸。
func TestFrpcTemplateConfig(t *testing.T) {
	root := filepath.Join(t.TempDir(), "guixudata")
	p := frpcDefaultConfig(root)
	if !strings.HasPrefix(p, root) || filepath.VolumeName(p) != filepath.VolumeName(root) {
		t.Fatalf("默认配置必须落在数据根内：%s", p)
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("默认位置不该凭空有配置")
	}
	if err := frpcWriteTemplate(p); err != nil {
		t.Fatal(err)
	}
	if got, err := frpcConfig(p); err != nil || got != p {
		t.Fatalf("生成的模板过不了校验闸：%v %v", got, err)
	}
	b, err := os.ReadFile(p)
	if err != nil || !strings.Contains(string(b), "serverAddr") {
		t.Fatalf("模板内容不符：%q %v", b, err)
	}
	// 已有配置绝不覆盖。
	if err := os.WriteFile(p, []byte("serverAddr = \"mine\""), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := frpcWriteTemplate(p); err == nil {
		t.Fatal("覆盖了既有配置")
	}
	b, _ = os.ReadFile(p)
	if string(b) != `serverAddr = "mine"` {
		t.Fatalf("既有配置被改动：%q", b)
	}
}

// TestFrpcDocgen 覆盖生成→解析回环与旧格式导入、校验闸。
func TestFrpcDocgen(t *testing.T) {
	p := frpcProject{ID: "p1", Name: "家里", Version: "v0.72.1", Server: frpcServer{
		Addr: "frp.example.com", Port: 7000, Token: "s3cret", Protocol: "kcp", TLS: true, Encrypt: true, LogLevel: "debug",
	}, Proxies: []frpcProxy{
		{Name: "ssh", Type: "tcp", LocalPort: 22, RemotePort: 6022},
		{Name: "web", Type: "http", LocalPort: 8080, Subdomain: "demo", Domains: "a.com, b.com"},
		{Name: "visit", Type: "xtcp", Visitor: true, ServerName: "peer", BindPort: 6000},
	}}
	body, err := frpcGenerateTOML(&p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`serverAddr = 'frp.example.com'`, `serverPort = 7000`, `token = 's3cret'`, `protocol = 'kcp'`, `[[proxies]]`, `remotePort = 6022`, `[[visitors]]`, `serverName = 'peer'`, `useEncryption = true`} {
		if !strings.Contains(body, want) {
			t.Fatalf("生成缺 %q：\n%s", want, body)
		}
	}
	back, err := frpcParseTOML(body)
	if err != nil {
		t.Fatal(err)
	}
	if back.Server.Addr != p.Server.Addr || back.Server.Token != p.Server.Token || back.Server.Encrypt != true {
		t.Fatalf("回环丢字段：%+v", back.Server)
	}
	if len(back.Proxies) != 3 {
		t.Fatalf("回环规则数不符：%+v", back.Proxies)
	}
	if back.Proxies[1].Domains != "a.com, b.com" || !back.Proxies[2].Visitor || back.Proxies[2].BindPort != 6000 {
		t.Fatalf("回环细节不符：%+v", back.Proxies)
	}
	// 旧格式 [common] + snake_case 也能读回。
	legacy := "[common]\nserver_addr = 'old.example.com'\nserver_port = 7000\ntoken = 'tk'\ntls_enable = true\n\n[[proxies]]\nname = 'p'\ntype = 'tcp'\nlocal_port = 3389\nremote_port = 33890\n"
	lp, err := frpcParseTOML(legacy)
	if err != nil || lp.Server.Addr != "old.example.com" || lp.Server.TLS != true || len(lp.Proxies) != 1 || lp.Proxies[0].RemotePort != 33890 {
		t.Fatalf("旧格式解析不符：%+v %v", lp, err)
	}
	// 校验闸：坏端口、重名、访客端类型、tcp 缺远程端口。
	bad := []func(*frpcProject){
		func(q *frpcProject) { q.Server.Port = 70000 },
		func(q *frpcProject) { q.Proxies[0].Name = "web" },
		func(q *frpcProject) { q.Proxies[2].Type = "tcp" },
		func(q *frpcProject) { q.Proxies[0].RemotePort = 0 },
	}
	for i, mutate := range bad {
		q := p
		q.Proxies = append([]frpcProxy(nil), p.Proxies...)
		mutate(&q)
		if _, err := frpcGenerateTOML(&q); err == nil {
			t.Fatalf("第 %d 种坏配置没被拦", i)
		}
	}
}

// TestFrpcProjectStore 覆盖严格档：不存在=空库；损坏=驻留拒写；好档往返。
func TestFrpcProjectStore(t *testing.T) {
	file := filepath.Join(t.TempDir(), "data", "frpc", "projects.json")
	db := openFrpcProjects(file)
	if db.loadErr != nil || len(db.projects) != 0 {
		t.Fatalf("不存在应视为空库：%v %+v", db.loadErr, db.projects)
	}
	db.projects = append(db.projects, frpcProject{ID: newFrpcID(), Name: "家里", Server: frpcServer{Addr: "a", Port: 7000}})
	if err := db.save(); err != nil {
		t.Fatal(err)
	}
	again := openFrpcProjects(file)
	if again.loadErr != nil || len(again.projects) != 1 || again.projects[0].Name != "家里" {
		t.Fatalf("往返不符：%v %+v", again.loadErr, again.projects)
	}
	if err := os.WriteFile(file, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	corrupt := openFrpcProjects(file)
	if corrupt.loadErr == nil {
		t.Fatal("损坏档必须报错驻留")
	}
	if err := corrupt.save(); err == nil {
		t.Fatal("损坏态必须拒写（防以空库覆盖）")
	}
	if raw, _ := os.ReadFile(file); string(raw) != "{broken" {
		t.Fatal("拒写必须原样保留损坏文件")
	}
}

// TestFrpcPageShowsInstalledFirstFrame 钉死这次回归：已下载的版本在页面首帧
// 就该出现在本地计数里，不许等任何在途动作完成才可见。
func TestFrpcPageShowsInstalledFirstFrame(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "versions", "frpc", "0.72.1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "frpc.exe"), []byte("inert"), 0o600); err != nil {
		t.Fatal(err)
	}
	inv := new(app.Invalidator)
	p := ui.NewPage(ui.PageConfig{Invalidator: inv, View: frpcPage(t.Context(), inv, root)})
	s, err := headless.Open(ui.Configure(p, app.Config{Width: 840, Height: 700}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	for _, h := range d.Snapshot().Hits {
		if h.Label == "版本管理" {
			if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	var joined string
	for _, l := range d.Snapshot().Labels {
		joined += l.Value + "\n"
	}
	if !strings.Contains(joined, "本地 1 个版本") {
		t.Fatalf("首帧切到版本管理就该见本地版本：%v", joined)
	}
}

// TestFrpcDraftRoundTrip 覆盖草稿换算：往返不丢字段、坏端口拦截、
// 版本候选含已绑但本地被删的档。
func TestFrpcDraftRoundTrip(t *testing.T) {
	p := frpcProject{ID: "p1", Name: "家里", Version: "v0.72.1", Server: frpcServer{
		Addr: "a.example.com", Port: 7000, Token: "tk", Protocol: "kcp", TLS: true, Encrypt: true, LogLevel: "debug",
	}, Proxies: []frpcProxy{
		{Name: "ssh", Type: "tcp", LocalIP: "127.0.0.1", LocalPort: 22, RemotePort: 6022},
		{Name: "v1", Type: "xtcp", Visitor: true, ServerName: "peer", BindAddr: "127.0.0.1", BindPort: 6000},
	}}
	d := draftFrom(p)
	back, err := d.toProject()
	if err != nil {
		t.Fatal(err)
	}
	if back.Name != p.Name || back.Version != p.Version || back.Server.Port != 7000 || back.Server.Protocol != "kcp" || !back.Server.TLS || !back.Server.Encrypt {
		t.Fatalf("服务端往返不符：%+v", back)
	}
	if len(back.Proxies) != 2 || back.Proxies[0].RemotePort != 6022 || !back.Proxies[1].Visitor || back.Proxies[1].BindPort != 6000 {
		t.Fatalf("规则往返不符：%+v", back.Proxies)
	}
	d.port = "70000"
	if _, err := d.toProject(); err == nil {
		t.Fatal("坏端口没拦")
	}
	items := frpcVersionItems([]string{"0.72.0"}, "0.72.1")
	if len(items) != 3 || items[0] != "" || items[2] != "0.72.1" {
		t.Fatalf("版本候选必须含空档与已绑档：%v", items)
	}
	if items := frpcVersionItems([]string{"0.72.1"}, "0.72.1"); len(items) != 2 {
		t.Fatalf("已装档不得重复：%v", items)
	}
}

func TestFrpcVersionsOrder(t *testing.T) {
	store := newFrpcStore(t.TempDir())
	for _, name := range []string{"0.9.0", "0.10.0", "1.0.0", "not-a-version"} {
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
	if strings.Join(got, ",") != "1.0.0,0.10.0,0.9.0" {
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
	m := newFrpcManager(func() {})
	settle := func(id string) frpcSnap {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			s := m.Snapshot(id)
			if s.State == "stopped" || s.State == "failed" {
				return s
			}
			if time.Now().After(deadline) {
				t.Fatalf("实例 %s 未收敛：%+v", id, s)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if _, err := frpcLaunch(context.Background(), m, "p1", exe, p, "家里", ""); err != nil {
		t.Fatal(err)
	}
	if s := settle("p1"); s.State != "stopped" || s.Exit != 0 {
		t.Fatalf("正常退出应收敛为 stopped/0：%+v", s)
	}
	// 校验不过：进程一个都不许起。
	t.Setenv("GUIXU_TEST_FRPC_PATH", "")
	if err := frpcVerify(context.Background(), exe, p); err == nil || strings.Contains(err.Error(), "fixture-sensitive-value") {
		t.Fatal("verification failure not sanitized")
	}
	if _, err := frpcLaunch(context.Background(), m, "p2", exe, p, "坏档", ""); err == nil {
		t.Fatal("launched after validation failure")
	}
	if s := m.Snapshot("p2"); s.State != "stopped" {
		t.Fatalf("校验失败不得留下实例：%+v", s)
	}
	// 绕过 launch 直接起（fixture 走 else 分支：吐敏感串后退出码 1）：
	// 日志必须脱敏，状态必须落 failed。
	other := filepath.Join(t.TempDir(), "other.toml")
	if err := os.WriteFile(other, []byte("# fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Start("p3", exe, other, []string{"fixture-sensitive-value"}); err != nil {
		t.Fatal(err)
	}
	if s := settle("p3"); s.State != "failed" || s.Exit != 1 {
		t.Fatalf("异常退出应收敛为 failed/1：%+v", s)
	}
	joined := strings.Join(m.Logs("p3", 20), "\n")
	if !strings.Contains(joined, "***") || strings.Contains(joined, "fixture-sensitive-value") {
		t.Fatalf("日志未脱敏：%q", joined)
	}
	// StopAll 幂等：全部收敛后调用不炸。
	m.StopAll()
}

// TestFrpcLegacyDirMigratesToVersions 钉住旧落位迁移：frpc-managed/vX.Y.Z
// 必须一次性搬进 versions/frpc/X.Y.Z，并在归墟账里留下 adopt 凭据。
func TestFrpcLegacyDirMigratesToVersions(t *testing.T) {
	root := t.TempDir()
	oldDir := filepath.Join(root, "frpc-managed", "v0.72.1")
	if err := os.MkdirAll(oldDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "frpc.exe"), []byte("inert"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := frpcMigrateLegacy(root); err != nil {
		t.Fatal(err)
	}
	store := newFrpcStore(root)
	got, err := store.versions()
	if err != nil || len(got) != 1 || got[0] != "0.72.1" {
		t.Fatalf("迁移后的落位版本不符：%v %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, "frpc-managed")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("旧 frpc-managed 目录应已清空移除：%v", err)
	}
	book, err := ledger.ReadOwnLedger(root)
	if err != nil {
		t.Fatal(err)
	}
	e := book.Entries[spec.AppFrpc]
	if e == nil || len(e.Versions) != 1 || e.Versions[0] != "0.72.1" {
		t.Fatalf("迁移未记账：%+v", e)
	}
	rec := e.Takeovers["0.72.1"]
	if rec.Kind != ledger.KindAdopt || rec.FromDir != oldDir || rec.Files != 1 || rec.ExeSHA256 == "" {
		t.Fatalf("迁移凭据不符：%+v", rec)
	}
	if e.ActiveVersion != "0.72.1" {
		t.Fatalf("首个迁移版本应认定生效：%q", e.ActiveVersion)
	}

	// 旧项目库里的 vX.Y.Z 绑定读入即归一成落位版本号。
	projFile := filepath.Join(root, "data", "frpc", "projects.json")
	if err := os.MkdirAll(filepath.Dir(projFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projFile, []byte(`{"projects":[{"id":"p1","name":"家里","version":"v0.72.1","server":{"addr":"a","port":7000}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	db := openFrpcProjects(projFile)
	if db.loadErr != nil || len(db.projects) != 1 || db.projects[0].Version != "0.72.1" {
		t.Fatalf("旧版本绑定未归一：%v %+v", db.loadErr, db.projects)
	}
}
