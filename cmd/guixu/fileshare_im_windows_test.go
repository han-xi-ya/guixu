package main

// fileshare_im_windows_test.go 夹具驱动「局域网快传」工作台全流程出图与断言：
// 未启动 → 高级设置展开 → 已启动(码+地址+徽章) → 扔文件成功(含重名递增/目录拒绝)
// → 扔文件失败 → 日志滚动(真 HTTP 造 下载/上传/便签/拒绝/未授权 事件) → 运行中禁用态
// → 已停止，两档宽度 × ≥8 态存 artifacts/speedtest（GUIXU_FRAME_DIR 门控出图，断言常跑）。
// 传输站绑随机高位端口只走回环，零真出网；「打开分享文件夹」(真 ShellExecute) 只验存在不点。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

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
type fsFrame struct{ *imFrame }

func (f *fsFrame) shot(state string) {
	f.t.Helper()
	dir := os.Getenv("GUIXU_FRAME_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	f.pump()
	name := fmt.Sprintf("P-fileshare-%s-%d.png", state, f.w)
	if err := f.s.Screenshot(filepath.Join(dir, name)); err != nil {
		f.t.Fatal(err)
	}
}

// seekTop 把各路滚动区送回顶部：先顶后翻，免得 seek 只向下够不到顶部控件。
func (f *fsFrame) seekTop() {
	f.t.Helper()
	for range 12 {
		x, y := float32(f.w)*0.5, float32(f.h)*0.6
		if err := f.d.Move(x, y); err != nil {
			f.t.Fatal(err)
		}
		if err := f.d.Scroll(gfx.ScrollEvent{X: x, Y: y, DeltaY: -4000, Precise: true}); err != nil {
			f.t.Fatal(err)
		}
	}
	f.pump()
}

// seek 小步双向扫滚动区直到标签上屏：每轮只推 140px 并复查，向下走完自动回扫向上，
// 窄档页底/页中控件在 440 视口里全靠它找位。
func (f *fsFrame) seek(word string) {
	f.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	x, y := float32(f.w)*0.5, float32(f.h)*0.6
	for rounds := 0; ; rounds++ {
		snap := f.pump()
		for _, l := range snap.Labels {
			if strings.Contains(l.Value, word) {
				return
			}
		}
		if time.Now().After(deadline) {
			var all []string
			for _, l := range snap.Labels {
				all = append(all, l.Value)
			}
			f.t.Fatalf("滚遍也找不到「%s」（宽 %d）：\n%s", word, f.w, strings.Join(all, "\n"))
		}
		if err := f.d.Move(x, y); err != nil {
			f.t.Fatal(err)
		}
		dy := float32(140)
		if rounds%24 >= 12 {
			dy = -140
		}
		if err := f.d.Scroll(gfx.ScrollEvent{X: x, Y: y, DeltaY: dy, Precise: true}); err != nil {
			f.t.Fatal(err)
		}
	}
}

// openFileshareFixture 起一页快传工作台：假数据根 + 随机高位端口 + 回环网卡提示，
// 返回页面框、传输站与分享根目录。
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
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	srv.SetConfig(fsx.Config{Port: port, ShareDir: share, InboxDir: inbox, MaxUploadBytes: 16})

	inv := new(app.Invalidator)
	view := newFileshareView(inv)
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
	return &fsFrame{&imFrame{t: t, s: s, d: s.Driver(), w: w, h: h}}, srv, share
}

func filesharePut(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fileshareHTTP 用页面同款访问 URL 造真实事件（下载/便签/上传/未授权），断言状态码。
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

	// ① 未启动：大钮 + 默认端口一行；右侧分享/日志空态。
	f.see("启动传输站")
	f.see("默认端口 18080")
	f.seek("选择文件扔进分享区…")
	f.see("扔进来的文件，手机扫码即可下载")
	f.seek("打开分享文件夹")
	f.seek("暂无传输动静")
	f.seek("▸ 高级设置")
	f.seekTop()
	f.shot("idle")

	// ② 高级设置折叠卡展开：端口/两目录+浏览/安全一句话。
	f.seek("▸ 高级设置")
	f.click("▸ 高级设置")
	f.seek("监听端口")
	f.see("分享根目录 · 访客可见的全部文件")
	f.seek("浏览…")
	f.see("收件夹 · 访客上传的落盘处")
	f.seek("只分享这一个目录")
	f.see("地址外泄=钥匙外泄")
	f.shot("advanced")

	// ③ 已启动（夹具直启，随机高位端口只走回环）：大码 + 地址逐条复制 + 运行徽章。
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	f.seekTop()
	f.seek("运行中 · 端口")
	f.see("传进0 传出0")
	f.see("复制")
	f.seek("停止传输站")
	f.seek("刷新网卡")
	f.seek("传输站已启动")
	f.seekTop()
	f.shot("running")

	// ④ 扔文件：两件成功 + 目录被拒；第二轮同文件触发重名递增。
	src := filepath.Join(t.TempDir(), "src")
	if err := os.MkdirAll(filepath.Join(src, "dropdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	filesharePut(t, filepath.Join(src, "dropfix.zip"), strings.Repeat("z", 3000))
	filesharePut(t, filepath.Join(src, "dropfix.txt"), "hello fileshare")
	f.seekTop()
	queueDrop(t, f, src, "dropfix.zip", "dropfix.txt", "dropdir")
	f.seek("选择文件扔进分享区…")
	f.click("选择文件扔进分享区…")
	f.see("2 件成功、1 件失败")
	f.seek("本次已扔 · 2 件")
	f.seek("「dropdir」不是普通文件")
	for _, name := range []string{"dropfix.zip", "dropfix.txt"} {
		if _, err := os.Stat(filepath.Join(share, name)); err != nil {
			t.Fatalf("扔进来的 %s 没落进分享根目录：%v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(share, "dropdir")); !os.IsNotExist(err) {
		t.Fatal("目录入参不该落进分享根目录")
	}
	f.seekTop()
	queueDrop(t, f, src, "dropfix.zip", "dropfix.txt")
	f.seek("选择文件扔进分享区…")
	f.click("选择文件扔进分享区…")
	f.see("2 件成功、1 件失败")
	f.seek("本机放入 dropfix (2).zip")
	if _, err := os.Stat(filepath.Join(share, "dropfix (2).zip")); err != nil {
		t.Fatalf("重名递增没落出 (2)：%v", err)
	}
	f.seekTop()
	f.seek("本次已扔 · 4 件")
	f.shot("drop-ok")

	// ⑤ 扔失败：源文件没了，逐件如实报，不折整体成功。
	f.seekTop()
	queueDrop(t, f, src, "drop-gone.bin")
	f.seek("选择文件扔进分享区…")
	f.click("选择文件扔进分享区…")
	f.see("1 件全部失败")
	f.seek("放入「drop-gone.bin」失败：读取源文件失败")
	f.shot("drop-fail")

	// ⑥ 日志滚动：真 HTTP 造 下载/便签/拒绝(超限)/上传/未授权 事件，徽章逐类上屏。
	u, err := url.Parse(srv.Status().URLs[0])
	if err != nil {
		t.Fatal(err)
	}
	base := u.Scheme + "://" + u.Host
	tok := u.Query().Get("token")
	filesharePut(t, filepath.Join(share, "sharefix.zip"), strings.Repeat("d", 5000))
	if code := fileshareHTTP(t, "GET", base+"/api/download?path=sharefix.zip&token="+tok, nil, ""); code != 200 {
		t.Fatalf("下载应 200，实得 %d", code)
	}
	noteBody, _ := json.Marshal(map[string]string{"text": "夹具便签一条"})
	if code := fileshareHTTP(t, "POST", base+"/api/note?token="+tok, noteBody, "application/json"); code != 200 {
		t.Fatalf("便签应 200，实得 %d", code)
	}
	// 上限 16 字节先撞拒绝，再热调大上限走成功上传。
	big, bigCT := fileshareUploadBody(t, "over-quota.bin", bytes.Repeat([]byte("x"), 100))
	if code := fileshareHTTP(t, "POST", base+"/api/upload?token="+tok, big, bigCT); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超限上传应 413，实得 %d", code)
	}
	cfg := srv.Config()
	cfg.MaxUploadBytes = 1 << 20
	srv.SetConfig(cfg)
	small, smallCT := fileshareUploadBody(t, "tiny.bin", []byte("up!"))
	if code := fileshareHTTP(t, "POST", base+"/api/upload?token="+tok, small, smallCT); code != 200 {
		t.Fatalf("上传应 200，实得 %d", code)
	}
	if code := fileshareHTTP(t, "GET", base+"/api/info", nil, ""); code != http.StatusUnauthorized {
		t.Fatalf("无令牌访问应 401，实得 %d", code)
	}
	f.seek("下载 sharefix.zip")
	f.seek("收到文本")
	f.seek("拒绝上传 over-quota.bin")
	f.seek("收到上传 tiny.bin")
	f.seek("拒绝未授权访问")
	f.seekTop()
	f.seek("传进1 传出1")
	f.seek("拒绝未授权访问")
	f.shot("log-rolling")

	// ⑦ 运行中禁用态：高级设置端口/目录钉死 + 「先停止再改」口径。
	f.seek("运行中：先停止再改端口/目录")
	f.seek("运行中改目录无效")
	f.shot("running-disabled")

	// ⑧ 停止回收：大钮回来、二维码收走，stop 事件进日志。
	f.seekTop()
	f.seek("停止传输站")
	f.click("停止传输站")
	f.seek("启动传输站")
	f.seek("传输站已停止")
	if labels := strings.Join(labelValues(f.pump()), "·"); strings.Contains(labels, "运行中 · 端口") {
		t.Fatal("停止后徽章还赖在屏上")
	}
	f.shot("stopped")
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
