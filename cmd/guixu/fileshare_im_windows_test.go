package main

// 夹具驱动快传工作台的两档宽度：连接、地址切换、文件发送/接收和高级设置/日志。
// HTTP 请求只走回环；收件夹操作记录交给资源管理器的路径，不启动本机程序。
// 设置 GUIXU_FRAME_DIR 可保存各状态的 PNG，未设置时只跑断言。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"guixu/internal/dataroot"
	fsx "guixu/internal/fileshare"
	"guixu/internal/ledger"
	gx "guixu/internal/ui"
)

// ---------- 纯函数表驱动：定名/清洗/拒绝/失败话术 ----------

func TestFileshareBaseName(t *testing.T) {
	cases := []struct {
		src  string
		want string
		bad  bool
	}{
		{`C:\tmp\downloads\a.zip`, "a.zip", false},
		{`\\srv\share\b.txt`, "b.txt", false},
		{`a.zip`, "a.zip", false},
		{`C:\dir\sub\`, "sub", false},
		{``, "", true},
		{`.`, "", true},
		{`..`, "", true},
		{`\`, "", true},
	}
	for _, tc := range cases {
		got, err := fileshareBaseName(tc.src)
		if tc.bad {
			if err == nil {
				t.Errorf("fileshareBaseName(%q) 应拒收，实得 %q", tc.src, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("fileshareBaseName(%q) = %q, %v; 要 %q", tc.src, got, err, tc.want)
		}
	}
}

func TestFileshareUniqueName(t *testing.T) {
	cases := []struct {
		base  string
		taken map[string]bool
		want  string
		bad   bool
	}{
		{"a.zip", nil, "a.zip", false},
		{"a.zip", map[string]bool{"a.zip": true}, "a (2).zip", false},
		{"a.zip", map[string]bool{"a.zip": true, "a (2).zip": true, "a (3).zip": true}, "a (4).zip", false},
		{"noext", map[string]bool{"noext": true}, "noext (2)", false},
		{"a.b.zip", map[string]bool{"a.b.zip": true}, "a.b (2).zip", false},
		{".env", map[string]bool{".env": true}, ".env (2)", false},
		{"x.txt", map[string]bool{"x.txt": true}, "x (2).txt", false},
	}
	for _, tc := range cases {
		got, err := fileshareUniqueName(tc.base, func(name string) bool { return tc.taken[name] })
		if err != nil || got != tc.want {
			t.Errorf("fileshareUniqueName(%q) = %q, %v; 要 %q", tc.base, got, err, tc.want)
		}
	}
	// 递增名全被占满：如实报错，不无限循环。
	_, err := fileshareUniqueName("full.zip", func(string) bool { return true })
	if err == nil || !strings.Contains(err.Error(), "同名文件过多") {
		t.Errorf("占满时应报「同名文件过多」，实得 %v", err)
	}
}

// dropFakeInfo 是注入用的最小 FileInfo。
type dropFakeInfo struct {
	dir bool
}

func (d dropFakeInfo) Name() string { return "" }
func (d dropFakeInfo) Size() int64  { return 0 }
func (d dropFakeInfo) Mode() os.FileMode {
	if d.dir {
		return os.ModeDir | 0o755
	}
	return 0o644
}
func (d dropFakeInfo) ModTime() time.Time { return time.Time{} }
func (d dropFakeInfo) IsDir() bool        { return d.dir }
func (d dropFakeInfo) Sys() any           { return nil }

func TestFileshareDropOne(t *testing.T) {
	const src = `C:\src\photo.zip`
	// okStat：源文件在、dropdir 是目录、分享根目录里没有同名占位。
	okStat := func(p string) (os.FileInfo, error) {
		switch {
		case strings.HasSuffix(p, "dropdir"):
			return dropFakeInfo{dir: true}, nil
		case strings.Contains(p, `D:\share`):
			return nil, fs.ErrNotExist
		default:
			return dropFakeInfo{}, nil
		}
	}
	okCopy := func(string, string) (int64, error) { return 2048, nil }

	cases := []struct {
		name     string
		root     string
		src      string
		stat     func(string) (os.FileInfo, error)
		copyFn   func(string, string) (int64, error)
		wantName string
		wantText string
		wantErr  string
	}{
		{
			name: "空根目录先说清", root: "", src: src, stat: okStat, copyFn: okCopy,
			wantErr: "请先在高级设置里填写分享根目录",
		},
		{
			name: "目录入参拒绝", root: `D:\share`, src: `C:\src\dropdir`, stat: okStat, copyFn: okCopy,
			wantErr: "「dropdir」不是普通文件",
		},
		{
			name: "源文件读不到", root: `D:\share`, src: src,
			stat: func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }, copyFn: okCopy,
			wantErr: `放入「photo.zip」失败：读取源文件失败`,
		},
		{
			name: "磁盘满逐件明说", root: `D:\share`, src: src, stat: okStat,
			copyFn:  func(string, string) (int64, error) { return 0, fmt.Errorf("write: no space left on device") },
			wantErr: `放入「photo.zip」失败：write: no space left on device`,
		},
		{
			name: "无权限逐件明说", root: `D:\share`, src: src, stat: okStat,
			copyFn:  func(string, string) (int64, error) { return 0, fmt.Errorf("access is denied") },
			wantErr: `放入「photo.zip」失败：access is denied`,
		},
		{
			name: "成功话术走全站口径", root: `D:\share`, src: src, stat: okStat, copyFn: okCopy,
			wantName: "photo.zip",
			wantText: "本机放入 photo.zip · " + ledger.SizeText(2048),
		},
		{
			name: "抢注即换名重投", root: `D:\share`, src: src,
			stat: func(p string) (os.FileInfo, error) {
				if p == src || strings.HasSuffix(p, `photo.zip`) || strings.HasSuffix(p, `photo (2).zip`) {
					return dropFakeInfo{}, nil // 原名被占；(2) 是竞态抢注者刚落盘的
				}
				return nil, fs.ErrNotExist
			},
			copyFn: func(_, dst string) (int64, error) {
				if strings.HasSuffix(dst, "photo.zip") || strings.HasSuffix(dst, "photo (2).zip") {
					return 0, os.ErrExist
				}
				return 10, nil
			},
			wantName: "photo (3).zip",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := fileshareDropOne(tc.root, tc.src, tc.stat, tc.copyFn)
			if tc.wantErr != "" {
				if got.Err == nil || !strings.Contains(got.Err.Error(), tc.wantErr) {
					t.Fatalf("应报含 %q 的失败，实得 %v", tc.wantErr, got.Err)
				}
				if got.Name != "" {
					t.Errorf("失败时不该有落盘名：%q", got.Name)
				}
				return
			}
			if got.Err != nil {
				t.Fatalf("不该失败：%v", got.Err)
			}
			if got.Name != tc.wantName {
				t.Errorf("落盘名 = %q; 要 %q", got.Name, tc.wantName)
			}
			if tc.wantText != "" && got.Text != tc.wantText {
				t.Errorf("日志话术 = %q; 要 %q", got.Text, tc.wantText)
			}
		})
	}
}

func TestFileshareEventBadge(t *testing.T) {
	cases := []struct {
		kind, want string
		danger     bool
	}{
		{"start", "启动", false},
		{"stop", "停止", false},
		{"download", "下载", false},
		{"upload", "上传", false},
		{"note", "便签", false},
		{"deny", "拒绝", true},
		{"reject", "拒绝", true},
		{"error", "异常", true},
		{"local", "放入", false},
		{"fail", "失败", true},
		{"mystery", "动静", false},
	}
	for _, tc := range cases {
		label, tone := fileshareEventBadge(tc.kind)
		if label != tc.want {
			t.Errorf("fileshareEventBadge(%q) = %q; 要 %q", tc.kind, label, tc.want)
		}
		if got := tone == gx.BadgeDanger; got != tc.danger {
			t.Errorf("fileshareEventBadge(%q) 色调危险位 = %v; 要 %v", tc.kind, got, tc.danger)
		}
	}
}

// ---------- 工作台夹具出图 ----------

// fsFrame 包一层 imFrame：复用画框助手，另加「滚到词再点」与 P-fileshare 命名出图。
type fsFrame struct {
	*imFrame
	hosts   []string
	hostErr error
	opened  chan string
}

func (f *fsFrame) shot(state string) {
	f.t.Helper()
	dir := os.Getenv("GUIXU_FRAME_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatal(err)
	}
	f.pump()
	name := fmt.Sprintf("P-fileshare-%s-%d.png", state, f.w)
	if err := f.s.Screenshot(filepath.Join(dir, name)); err != nil {
		f.t.Fatal(err)
	}
}

// seekTop 将工作台滚回顶部。
func (f *fsFrame) seekTop() {
	f.scroll(-4000)
}

// seek 从工作台顶部小步向下滚动，直到标签可见。
func (f *fsFrame) seek(word string) {
	f.t.Helper()
	f.seekTop()
	for range 20 {
		snap := f.pump()
		for _, l := range snap.Labels {
			if strings.Contains(l.Value, word) {
				return
			}
		}
		f.scroll(100)
	}
	f.t.Fatalf("滚遍也找不到「%s」（宽 %d）：\n%s", word, f.w, strings.Join(labelValues(f.pump()), "\n"))
}

func (f *fsFrame) scroll(dy float32) {
	f.t.Helper()
	// 从卡片左侧边缘滚动整页，不把滚轮送给内层的日志列表。
	x, y := float32(16), float32(f.h)*0.5
	if err := f.d.Move(x, y); err != nil {
		f.t.Fatal(err)
	}
	if err := f.d.Scroll(gfx.ScrollEvent{X: x, Y: y, DeltaY: dy, Precise: true}); err != nil {
		f.t.Fatal(err)
	}
	f.pump()
}

// openFileshareFixture 隔离数据根、端口、网卡枚举和资源管理器。
func openFileshareFixture(t *testing.T, w, h int) (*fsFrame, *fsx.Server, string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	t.Setenv("GUIXU_DATA_ROOT", filepath.Join(root, "guixu"))
	share := filepath.Join(root, "share")
	inbox := filepath.Join(root, "inbox")
	for _, d := range []string{share, inbox} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// 换掉全局单例，让本页夹具用临时根（测试间互不吃残留状态）。
	fileshareMu.Lock()
	if fileshareSrv != nil && fileshareSrv.Running() {
		_ = fileshareSrv.Stop()
	}
	fileshareSrv = nil
	fileshareMu.Unlock()

	srv := getFileshareServer()
	wantShare := filepath.Join(dataroot.Root(), "data", "fileshare")
	if cfg := srv.Config(); cfg.ShareDir != wantShare || cfg.InboxDir != filepath.Join(wantShare, "inbox") {
		t.Fatalf("unsafe/default fileshare paths: share=%q inbox=%q", cfg.ShareDir, cfg.InboxDir)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	srv.SetConfig(fsx.Config{Port: port, ShareDir: share, InboxDir: inbox, MaxUploadBytes: 16})

	inv := new(app.Invalidator)
	f := &fsFrame{hosts: []string{"192.168.80.20", "192.168.80.30"}, opened: make(chan string, 1)}
	view := fileshareView(srv, inv, func() ([]string, error) { return f.hosts, f.hostErr }, func(dir string) error {
		f.opened <- dir
		return nil
	})
	page := ui.NewPage(ui.PageConfig{Invalidator: inv, View: func(c ui.C) {
		ui.Column(c).Fill().Pad(12).Background(c.Theme().Background).Children(func() { view(c) })
	}})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: w, Height: h}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = srv.Stop()
		s.Close()
		// 收摊全局单例，别让下一位测试捡到临时根的残站。
		fileshareMu.Lock()
		fileshareSrv = nil
		fileshareMu.Unlock()
	})
	f.imFrame = &imFrame{t: t, s: s, d: s.Driver(), w: w, h: h}
	return f, srv, share
}

func filesharePut(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fileshareHTTP 用真实回环请求生成传输日志。
func fileshareHTTP(t *testing.T, method, raw string, body []byte, contentType string) int {
	t.Helper()
	req, err := http.NewRequest(method, raw, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func fileshareUploadBody(t *testing.T, name string, payload []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), mw.FormDataContentType()
}

// TestFileshareWorkbenchStates 两档宽度 × ≥8 态全流程。
func TestFileshareWorkbenchStates(t *testing.T) {
	for _, size := range [][2]int{{1080, 720}, {640, 440}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprintf("w%d", w), func(t *testing.T) {
			runFileshareStates(t, w, h)
		})
	}
}

func runFileshareStates(t *testing.T, w, h int) {
	f, srv, share := openFileshareFixture(t, w, h)

	// ① 初屏三项动作均可见，收件入口在启动前就能使用。
	f.see("连接设备")
	f.see("启动传输站")
	f.see("从电脑发送")
	f.see("选择文件…")
	f.see("打开分享文件夹")
	f.see("接收到电脑")
	f.see("已收到 0 件")
	f.see("打开收件夹")
	inbox := srv.Config().InboxDir
	f.expectFolder("打开收件夹", inbox)
	f.seekTop()
	f.shot("idle")
	chosenShare := filepath.Join(t.TempDir(), "要分享的目录")
	if err := os.MkdirAll(filepath.Join(chosenShare, "子目录"), 0o755); err != nil {
		t.Fatal(err)
	}
	filesharePut(t, filepath.Join(chosenShare, "子目录", "说明.txt"), "共享现有文件，无需复制")
	filesharePut(t, filepath.Join(share, "old-root.txt"), "旧目录不再分享")
	if err := f.d.QueueOpenDirectory("", app.ErrCanceled); err != nil {
		t.Fatal(err)
	}
	f.click("选择分享目录…")
	f.expectFolder("打开分享文件夹", share)
	if err := f.d.QueueOpenDirectory(chosenShare, nil); err != nil {
		t.Fatal(err)
	}
	f.click("选择分享目录…")
	f.see("分享目录：要分享的目录")
	f.expectFolder("打开分享文件夹", chosenShare)
	f.shot("directory-selected")
	share = chosenShare

	// ② 高级设置只保留端口与收件夹。
	f.seek("▸ 高级设置")
	f.click("▸ 高级设置")
	f.seek("监听端口")
	f.seek("收件夹 · 保存访客上传的文件")
	f.seek("若收件夹也在其中")
	f.seek("监听端口")
	f.shot("advanced")

	// ③ 点击启动并切换接入地址：链接、二维码与复制值一起更新。
	f.seekTop()
	f.click("启动传输站")
	f.see("运行中 · 端口")
	address := func(host string) string { return fmt.Sprintf("http://%s:%d/", host, srv.Status().Port) }
	first := address("192.168.80.20")
	second := address("192.168.80.30")
	qr := f.expectAddress(first, true)
	f.clickSelect("选择访问地址")
	f.click(second)
	selectedQR := f.expectAddress(second, true)
	if selectedQR == qr {
		t.Fatal("切换地址后二维码未更新")
	}
	f.expectFirstScreenActions()
	f.shot("running")

	f.hosts = []string{"192.168.80.10", "192.168.80.30"}
	f.click("刷新地址")
	if got := f.expectAddress(second, true); got != selectedQR {
		t.Fatal("仍可用的地址应保留，二维码不应重建")
	}
	f.hostErr = errors.New("夹具网卡枚举失败")
	f.click("刷新地址")
	f.see("读取网卡失败，访问地址未更新")
	f.expectAddress(second, true)
	f.hostErr = nil
	f.hosts = []string{"192.168.80.10", "192.168.80.20"}
	f.click("刷新地址")
	f.expectAddress(address("192.168.80.10"), true)
	f.hosts = nil
	f.click("刷新地址")
	f.see("未找到可用的私网 IPv4 地址")
	base := strings.TrimSuffix(address("127.0.0.1"), "/")
	f.expectAddress(base+"/", false)
	f.shot("local-only")
	config := srv.Config()
	if config.ShareDir != chosenShare || config.InboxDir != inbox {
		t.Fatalf("选目录后应只切换分享根：%+v", config)
	}
	resp, err := http.Get(base + "/api/download?path=" + url.QueryEscape("子目录/说明.txt"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || string(file) != "共享现有文件，无需复制" {
		t.Fatalf("选中的目录应直接提供子目录文件：%d %q %v", resp.StatusCode, file, err)
	}
	if code := fileshareHTTP(t, "GET", base+"/api/download?path=old-root.txt", nil, ""); code != http.StatusNotFound {
		t.Fatalf("旧目录仍可下载：%d", code)
	}
	f.seek("选择分享目录…")
	if !slices.ContainsFunc(f.pump().Hits, func(hit gfx.Hit) bool {
		return hit.Role == gfx.RoleButton && hit.Label == "选择分享目录…" && hit.Disabled
	}) {
		t.Fatal("正在共享时应显示但禁用目录切换")
	}

	// ④ 添加分享文件：两件成功 + 目录被拒；第二轮同名文件递增。
	src := filepath.Join(t.TempDir(), "src")
	if err := os.MkdirAll(filepath.Join(src, "dropdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	filesharePut(t, filepath.Join(src, "dropfix.zip"), strings.Repeat("z", 3000))
	filesharePut(t, filepath.Join(src, "dropfix.txt"), "hello fileshare")
	f.seekTop()
	queueDrop(t, f, src, "dropfix.zip", "dropfix.txt", "dropdir")
	f.seek("选择文件…")
	f.click("选择文件…")
	f.see("2 件成功、1 件失败")
	f.seek("「dropdir」不是普通文件")
	for _, name := range []string{"dropfix.zip", "dropfix.txt"} {
		if _, err := os.Stat(filepath.Join(share, name)); err != nil {
			t.Fatalf("添加的 %s 没复制到分享根目录：%v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(share, "dropdir")); !os.IsNotExist(err) {
		t.Fatal("目录入参不该落进分享根目录")
	}
	f.seekTop()
	queueDrop(t, f, src, "dropfix.zip", "dropfix.txt")
	f.seek("选择文件…")
	f.click("选择文件…")
	f.see("已添加 2 件分享文件")
	f.seek("本机放入 dropfix (2).zip")
	if _, err := os.Stat(filepath.Join(share, "dropfix (2).zip")); err != nil {
		t.Fatalf("重名递增没落出 (2)：%v", err)
	}
	f.seekTop()
	f.shot("drop-ok")

	// ⑤ 源文件已不存在时，逐件如实记录失败。
	f.seekTop()
	queueDrop(t, f, src, "drop-gone.bin")
	f.seek("选择文件…")
	f.click("选择文件…")
	f.see("1 件全部失败")
	f.seek("放入「drop-gone.bin」失败：读取源文件失败")
	f.shot("drop-fail")

	// ⑥ 日志滚动：真 HTTP 造 下载/便签/拒绝(超限)/上传 事件，徽章逐类上屏。
	filesharePut(t, filepath.Join(share, "sharefix.zip"), strings.Repeat("d", 5000))
	if code := fileshareHTTP(t, "GET", base+"/api/download?path=sharefix.zip", nil, ""); code != 200 {
		t.Fatalf("下载应 200，实得 %d", code)
	}
	noteText := "夹具便签一条\n第二行原样保留"
	noteBody, _ := json.Marshal(map[string]string{"text": noteText})
	if code := fileshareHTTP(t, "POST", base+"/api/note", noteBody, "application/json"); code != 200 {
		t.Fatalf("便签应 200，实得 %d", code)
	}
	f.seek("文本便签 · 1")
	f.click("文本便签 · 1")
	f.seek("夹具便签一条")
	f.seek("第二行原样保留")
	f.seek("复制文本")
	f.click("复制文本")
	if got := f.d.Clipboard(); got != noteText {
		t.Fatalf("复制的不是完整便签：%q", got)
	}
	f.shot("notes")
	if code := fileshareHTTP(t, "POST", base+"/api/note", []byte(`{"text":"第二条便签"}`), "application/json"); code != 200 {
		t.Fatalf("第二条便签应 200，实得 %d", code)
	}
	f.seek("复制文本")
	f.click("复制文本")
	if got := f.d.Clipboard(); got != "第二条便签" {
		t.Fatalf("打开便签时没有跟随最新一条：%q", got)
	}
	older := srv.RecentNotes()[1]
	f.seek("第二条便签")
	f.clickSelect("选择收到的文本便签")
	f.click(older.TimeText + " · 夹具便签一条")
	f.seek("第二行原样保留")
	f.seek("复制文本")
	f.click("复制文本")
	if got := f.d.Clipboard(); got != noteText {
		t.Fatalf("选中旧便签后复制文本错误：%q", got)
	}
	f.seek("收起便签")
	f.click("收起便签")
	// 上限 16 字节先撞拒绝，再热调大上限走成功上传。
	big, bigCT := fileshareUploadBody(t, "over-quota.bin", bytes.Repeat([]byte("x"), 100))
	if code := fileshareHTTP(t, "POST", base+"/api/upload", big, bigCT); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超限上传应 413，实得 %d", code)
	}
	cfg := srv.Config()
	cfg.MaxUploadBytes = 1 << 20
	srv.SetConfig(cfg)
	small, smallCT := fileshareUploadBody(t, "tiny.bin", []byte("up!"))
	if code := fileshareHTTP(t, "POST", base+"/api/upload", small, smallCT); code != 200 {
		t.Fatalf("上传应 200，实得 %d", code)
	}
	if code := fileshareHTTP(t, "GET", base+"/api/info", nil, ""); code != http.StatusOK {
		t.Fatalf("去令牌后裸访问应 200，实得 %d", code)
	}
	if payload, err := os.ReadFile(filepath.Join(inbox, "tiny.bin")); err != nil || string(payload) != "up!" {
		t.Fatalf("上传文件没落到收件夹：内容 %q，错误 %v", payload, err)
	}
	f.seek("已收到 1 件")
	f.expectFolder("打开收件夹", inbox)
	f.shot("received")
	f.seek("下载 sharefix.zip")
	f.seek("收到文本")
	f.seek("拒绝上传 over-quota.bin")
	f.seek("收到上传 tiny.bin")
	f.shot("log-rolling")

	// ⑦ 运行中的设置里端口、目录不可修改。
	f.seek("停止后可修改端口和目录")
	f.seek("监听端口")
	for _, label := range []string{"端口", "收件夹"} {
		f.seekDisabledField(label)
	}
	f.shot("running-disabled")

	// ⑧ 停止回收：大钮回来、二维码收走，stop 事件进日志。
	f.seekTop()
	f.seek("停止传输站")
	f.click("停止传输站")
	f.seek("启动传输站")
	if got := fileshareQRID(f.pump()); got != 0 {
		t.Fatalf("停止后还显示二维码：%d", got)
	}
	f.seek("传输站已停止")
	if labels := strings.Join(labelValues(f.pump()), "·"); strings.Contains(labels, "运行中 · 端口") {
		t.Fatal("停止后徽章还赖在屏上")
	}
	f.seekTop()
	f.shot("stopped")
}

func (f *fsFrame) expectFirstScreenActions() {
	f.t.Helper()
	f.seekTop()
	snap := f.pump()
	for _, name := range []string{"选择文件…", "打开收件夹"} {
		found := false
		for _, hit := range snap.Hits {
			if hit.Label == name && !hit.Disabled && hit.Bounds.Y >= 0 && hit.Bounds.Y+hit.Bounds.Height <= float32(f.h) {
				found = true
				break
			}
		}
		if !found {
			f.t.Fatalf("运行时 %dx%d 首屏没有完整显示 %s", f.w, f.h, name)
		}
	}
}

func (f *fsFrame) expectFolder(label, want string) {
	f.t.Helper()
	f.seek(label)
	f.click(label)
	select {
	case got := <-f.opened:
		if got != want {
			f.t.Fatalf("%s传入 %q；要 %q", label, got, want)
		}
	case <-time.After(2 * time.Second):
		f.t.Fatalf("点击%s后没有打开目录", label)
	}
}

func (f *fsFrame) clickSelect(label string) {
	f.t.Helper()
	for _, hit := range f.pump().Hits {
		if hit.Role == gfx.RoleCombobox && hit.Label == label && !hit.Disabled {
			if err := f.d.Click(hit.Bounds.X+hit.Bounds.Width/2, hit.Bounds.Y+hit.Bounds.Height/2); err != nil {
				f.t.Fatal(err)
			}
			return
		}
	}
	f.t.Fatalf("找不到选择器 %q", label)
}

func (f *fsFrame) expectAddress(want string, multiple bool) uint64 {
	f.t.Helper()
	f.seekTop()
	f.see(want)
	snap := f.pump()
	var selector bool
	for _, hit := range snap.Hits {
		selector = selector || hit.Role == gfx.RoleCombobox
	}
	if selector != multiple {
		f.t.Fatalf("地址 %q 的选择器可见 = %v；要 %v", want, selector, multiple)
	}
	qr := fileshareQRID(snap)
	if qr == 0 {
		f.t.Fatalf("地址 %q 没有可见的二维码", want)
	}
	f.click("复制地址")
	if got := f.d.Clipboard(); got != want {
		f.t.Fatalf("复制地址得到 %q；要 %q", got, want)
	}
	return qr
}

func fileshareQRID(snap app.Snapshot) uint64 {
	for _, label := range snap.Labels {
		if label.BitmapID&(1<<50) != 0 {
			return label.BitmapID
		}
	}
	return 0
}

func (f *fsFrame) seekDisabledField(name string) {
	f.t.Helper()
	f.seekTop()
	for range 20 {
		for _, hit := range f.pump().Hits {
			if hit.Role == gfx.RoleTextField && hit.Label == name {
				if !hit.Disabled {
					f.t.Fatalf("运行中仍可编辑 %q", name)
				}
				return
			}
		}
		f.scroll(100)
	}
	f.t.Fatalf("运行中找不到设置字段 %q", name)
}

// queueDrop 预排一次文件框回执（含绝对化路径拼接）。
func queueDrop(t *testing.T, f *fsFrame, dir string, names ...string) {
	t.Helper()
	paths := make([]string, 0, len(names))
	for _, n := range names {
		paths = append(paths, filepath.Join(dir, n))
	}
	if err := f.d.QueueOpenFiles(paths, nil); err != nil {
		t.Fatal(err)
	}
}

func labelValues(snap app.Snapshot) []string {
	var out []string
	for _, l := range snap.Labels {
		out = append(out, l.Value)
	}
	return out
}
