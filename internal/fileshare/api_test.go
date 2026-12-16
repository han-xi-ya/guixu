package fileshare

// 处理面集成测试：httptest 直调 handler 表（与 Start 共用同一张路由表），
// 假钟注入；覆盖列目录、下载（含 Range）、上传落盘与限额、便签往返。

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// doReq 走完整处理链发一次请求（token 通道由调用方自选）。
func doReq(t *testing.T, h http.Handler, method, target string, header map[string]string, body []byte, cookie string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	for k, v := range header {
		req.Header.Set(k, v)
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestListAndDownload(t *testing.T) {
	s := newTestServer(t)
	share := s.Config().ShareDir
	if err := os.MkdirAll(filepath.Join(share, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := []byte("hello guixu fileshare")
	if err := os.WriteFile(filepath.Join(share, "docs", "a.txt"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(share, "root.md"), []byte("#"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(share, ".secret"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2026, 12, 12, 9, 30, 5, 0, time.Local)
	if err := os.Chtimes(filepath.Join(share, "root.md"), fixed, fixed); err != nil {
		t.Fatal(err)
	}

	// 根目录列表：目录在前，点开头隐藏项不暴露。
	rec := doReq(t, s.handler(), "GET", "/api/list?dir=", nil, nil, "")
	if rec.Code != 200 {
		t.Fatalf("list 状态码 = %d（%q）", rec.Code, rec.Body.String())
	}
	var out struct {
		Dir     string  `json:"dir"`
		Entries []entry `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Entries) != 2 {
		t.Fatalf("条目 = %v, want docs+root.md（.secret 应隐藏）", out.Entries)
	}
	if !out.Entries[0].Dir || out.Entries[0].Name != "docs" {
		t.Fatalf("目录应排在最前：%v", out.Entries)
	}
	if got := out.Entries[1]; got.Name != "root.md" || got.SizeText != "1 B" || got.TimeText != "2026-12-12 09:30" {
		t.Fatalf("后端格式化文案异常：%+v", got)
	}

	// 子目录列表的 path 是根内相对口径。
	rec = doReq(t, s.handler(), "GET", "/api/list?dir=docs", nil, nil, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Entries) != 1 || out.Entries[0].Path != "docs/a.txt" ||
		out.Entries[0].SizeText != humanBytes(int64(len(body))) {
		t.Fatalf("子目录条目异常：%+v", out.Entries)
	}

	// 下载：整取与 Range 断点。
	rec = doReq(t, s.handler(), "GET", "/api/download?path=docs/a.txt", nil, nil, "")
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), body) {
		t.Fatalf("下载 = %d/%q", rec.Code, rec.Body.String())
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "a.txt") {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	rec = doReq(t, s.handler(), "GET", "/api/download?path=docs%2Fa.txt",
		map[string]string{"Range": "bytes=6-10"}, nil, "")
	if rec.Code != 206 || rec.Body.String() != "guixu" {
		t.Fatalf("Range 下载 = %d/%q", rec.Code, rec.Body.String())
	}

	// 账本与事件：两次下载（一次整取）累计，文案含文件名。
	st := s.Status()
	if st.Downloads != 2 || st.BytesDown != int64(len(body))+5 {
		t.Fatalf("下载账本 = %d 次 / %d 字节", st.Downloads, st.BytesDown)
	}
	ev := s.RecentEvents()
	if len(ev) == 0 || ev[len(ev)-1].Kind != "download" ||
		!strings.Contains(ev[len(ev)-1].Text, "a.txt") {
		t.Fatalf("下载事件异常：%v", ev)
	}

	// 穿越下载：如实 400。
	rec = doReq(t, s.handler(), "GET", "/api/download?path=../outside.bin", nil, nil, "")
	if rec.Code != 400 {
		t.Fatalf("穿越下载 = %d, want 400", rec.Code)
	}
	// 目录不可当文件下载。
	rec = doReq(t, s.handler(), "GET", "/api/download?path=docs", nil, nil, "")
	if rec.Code != 404 {
		t.Fatalf("下载目录 = %d, want 404", rec.Code)
	}
}

func TestShareCannotReadOutsideDirectoryLinks(t *testing.T) {
	s := newTestServer(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "private.txt"), []byte("not shared"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(s.Config().ShareDir, "linked")); err != nil {
		t.Skipf("cannot create directory link: %v", err)
	}
	for _, route := range []string{"/api/list?dir=linked", "/api/download?path=linked/private.txt"} {
		if rec := doReq(t, s.handler(), "GET", route, nil, nil, ""); rec.Code != http.StatusNotFound {
			t.Fatalf("分享目录外的文件不可读取：%s = %d", route, rec.Code)
		}
	}
}

func TestConcurrentUploadsKeepBothFiles(t *testing.T) {
	s := newTestServer(t)
	h := s.handler()
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	for _, contents := range []string{"first phone", "second phone"} {
		body, contentType := uploadBody(t, [][2]string{{"same.txt", contents}})
		go func() {
			<-start
			responses <- doReq(t, h, "POST", "/api/upload", map[string]string{"Content-Type": contentType}, body.Bytes(), "")
		}()
	}
	close(start)
	for range 2 {
		if rec := <-responses; rec.Code != http.StatusOK {
			t.Fatalf("并发上传失败：%d %s", rec.Code, rec.Body.String())
		}
	}
	inbox := s.Config().InboxDir
	seen := make(map[string]bool, 2)
	for _, name := range []string{"same.txt", "same-1.txt"} {
		data, err := os.ReadFile(filepath.Join(inbox, name))
		if err != nil {
			t.Fatal(err)
		}
		seen[string(data)] = true
	}
	if !seen["first phone"] || !seen["second phone"] {
		t.Fatalf("同名文件相互覆盖：%v", seen)
	}
}

func TestImagePreviewDoesNotCountAsDownload(t *testing.T) {
	s := newTestServer(t)
	h := s.handler()
	share := s.Config().ShareDir
	png := []byte("\x89PNG\r\n\x1a\nimage")
	for name, data := range map[string][]byte{"image.png": png, "not-an-image.png": []byte("<html><script></script>")} {
		if err := os.WriteFile(filepath.Join(share, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	preview := doReq(t, h, "GET", "/api/download?preview=1&path=image.png", nil, nil, "")
	if preview.Code != 200 || !bytes.Equal(preview.Body.Bytes(), png) || preview.Header().Get("Content-Type") != "image/png" || preview.Header().Get("Content-Disposition") != "" {
		t.Fatalf("图片没有以内联方式返回：%d %v", preview.Code, preview.Header())
	}
	wrongType := doReq(t, h, "GET", "/api/download?preview=1&path=not-an-image.png", nil, nil, "")
	if wrongType.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("伪装成图片的内容不该内联：%d", wrongType.Code)
	}
	badRange := doReq(t, h, "GET", "/api/download?path=image.png", map[string]string{"Range": "bytes=100-"}, nil, "")
	if badRange.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("无效范围应拒绝：%d", badRange.Code)
	}
	if st := s.Status(); st.Downloads != 0 || st.BytesDown != 0 || len(s.RecentEvents()) != 0 {
		t.Fatalf("预览和失败请求不应记为下载：%+v", st)
	}
}

func TestUploadReportsAlreadySavedFilesOnLimit(t *testing.T) {
	s := newTestServer(t)
	cfg := s.Config()
	cfg.MaxUploadBytes = 4
	s.SetConfig(cfg)
	bd, ct := uploadBody(t, [][2]string{{"saved.txt", "sent"}, {"too-large.txt", "unsent"}})
	rec := doReq(t, s.handler(), "POST", "/api/upload", map[string]string{"Content-Type": ct}, bd.Bytes(), "")
	var result struct {
		Saved []struct{ Name string }
		Error string
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); rec.Code != http.StatusRequestEntityTooLarge || err != nil ||
		len(result.Saved) != 1 || result.Saved[0].Name != "saved.txt" || result.Error == "" {
		t.Fatalf("部分成功应告知已落盘的文件：%d %s", rec.Code, rec.Body.String())
	}
	if data, err := os.ReadFile(filepath.Join(cfg.InboxDir, "saved.txt")); err != nil || string(data) != "sent" {
		t.Fatalf("先收到的文件不应丢失：%q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(cfg.InboxDir, "too-large.txt")); !os.IsNotExist(err) {
		t.Fatalf("超限文件不应残留：%v", err)
	}
}

// uploadBody 组一个 multipart 请求体。
func uploadBody(t *testing.T, files [][2]string) (buf *bytes.Buffer, contentType string) {
	t.Helper()
	buf = &bytes.Buffer{}
	mw := multipart.NewWriter(buf)
	for _, f := range files {
		part, err := mw.CreateFormFile("file", f[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(part, f[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf, mw.FormDataContentType()
}

func TestUploadLandsAndLimits(t *testing.T) {
	s := newTestServer(t)
	const max = 16 // 测试用的小上限
	cfg := s.Config()
	cfg.MaxUploadBytes = max
	s.applyConfig(cfg)

	// 多文件正常落收件夹；恶意文件名被收成安全基名。
	bd, ct := uploadBody(t, [][2]string{{"notes.txt", "note-one"}, {`C:\evil\..\payload.bin`, "payload"}})
	rec := doReq(t, s.handler(), "POST", "/api/upload", map[string]string{"Content-Type": ct}, bd.Bytes(), "")
	if rec.Code != 200 {
		t.Fatalf("上传 = %d/%q", rec.Code, rec.Body.String())
	}
	var resp struct {
		Saved []struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
		} `json:"saved"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	inbox := s.Config().InboxDir
	if len(resp.Saved) != 2 {
		t.Fatalf("落盘数 = %d", len(resp.Saved))
	}
	if _, err := os.Stat(filepath.Join(inbox, "notes.txt")); err != nil {
		t.Fatalf("notes.txt 未落收件夹：%v", err)
	}
	if _, err := os.Stat(filepath.Join(inbox, "payload.bin")); err != nil {
		t.Fatalf("恶意名未收口落盘：%v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(inbox), "payload.bin")); err == nil {
		t.Fatal("上传逃出了收件夹！")
	}

	// 超限：单文件超上限 → 413 且不留半成品。
	bd, ct = uploadBody(t, [][2]string{{"big.bin", strings.Repeat("A", max+1)}})
	req := httptest.NewRequest("POST", "/api/upload", bd)
	req.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	s.handler().ServeHTTP(rec, req)
	if rec.Code != 413 {
		t.Fatalf("超限上传 = %d, want 413（%q）", rec.Code, rec.Body.String())
	}
	entries, err := os.ReadDir(inbox)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "big") {
			t.Fatalf("超限文件残留半成品：%s", e.Name())
		}
	}
	// 拒绝事件已记账（文案含上限）。
	ev := s.RecentEvents()
	found := false
	for _, e := range ev {
		if e.Kind == "reject" && strings.Contains(e.Text, "16 B") {
			found = true
		}
	}
	if !found {
		t.Fatalf("未见拒绝事件：%v", ev)
	}

	// 同名不覆盖：第二次同名上传自动改名。
	bd, ct = uploadBody(t, [][2]string{{"notes.txt", "note-two"}})
	rec = doReq(t, s.handler(), "POST", "/api/upload", map[string]string{"Content-Type": ct}, bd.Bytes(), "")
	if rec.Code != 200 {
		t.Fatalf("同名上传 = %d", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(inbox, "notes-1.txt")); err != nil {
		t.Fatalf("同名未改名防撞：%v", err)
	}
	if first, err := os.ReadFile(filepath.Join(inbox, "notes.txt")); err != nil || string(first) != "note-one" {
		t.Fatalf("原名文件被覆盖：%q", first)
	}

	// 账本：3 个文件共 8+7+8 字节。
	st := s.Status()
	if st.Uploads != 3 || st.BytesUp != 23 || st.BytesUpText != humanBytes(23) {
		t.Fatalf("上传账本 = %+v", st)
	}
}

func TestUploadDisabled(t *testing.T) {
	s := newTestServer(t)
	off := false
	cfg := s.Config()
	cfg.AllowUpload = &off
	s.applyConfig(cfg)
	bd, ct := uploadBody(t, [][2]string{{"a.txt", "x"}})
	rec := doReq(t, s.handler(), "POST", "/api/upload", map[string]string{"Content-Type": ct}, bd.Bytes(), "")
	if rec.Code != 403 {
		t.Fatalf("关闭上传后 = %d, want 403", rec.Code)
	}
}

func TestNoteRoundTrip(t *testing.T) {
	s := newTestServer(t)
	h := s.handler()

	// 发一条（含换行与中文）。
	text := "第一行\n第二行 · 链接 https://example.invalid/x?a=1"
	rec := doReq(t, h, "POST", "/api/note",
		map[string]string{"Content-Type": "application/json"}, []byte(jsonBody(t, text)), "")
	if rec.Code != 200 {
		t.Fatalf("发便签 = %d/%q", rec.Code, rec.Body.String())
	}

	// 即时可见：列表带后端格式化时间（假钟）与来源。
	rec = doReq(t, h, "GET", "/api/notes", nil, nil, "")
	var list struct {
		Notes []Note `json:"notes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Notes) != 1 || list.Notes[0].Text != text ||
		list.Notes[0].TimeText != "2026-12-12 09:30" {
		t.Fatalf("便签往返异常：%+v", list.Notes)
	}
	if list.Notes[0].From != "192.0.2.1" {
		t.Fatalf("来源 IP 异常：%q", list.Notes[0].From)
	}

	// 空文本 400；过大 413；上限边缘 64 KiB 收得下。
	rec = doReq(t, h, "POST", "/api/note", map[string]string{"Content-Type": "application/json"},
		[]byte(`{"text":"   "}`), "")
	if rec.Code != 400 {
		t.Fatalf("空文本 = %d, want 400", rec.Code)
	}
	rec = doReq(t, h, "POST", "/api/note", map[string]string{"Content-Type": "application/json"},
		[]byte(jsonBody(t, strings.Repeat("长", (maxNoteBytes/3)+8))), "")
	if rec.Code != 413 {
		t.Fatalf("超长文本 = %d, want 413", rec.Code)
	}
	rec = doReq(t, h, "POST", "/api/note", map[string]string{"Content-Type": "application/json"},
		[]byte(jsonBody(t, strings.Repeat("x", maxNoteBytes))), "")
	if rec.Code != 200 {
		t.Fatalf("恰达上限的文本 = %d/%q, want 200", rec.Code, rec.Body.String())
	}
	// 环形账只留最近 maxNotesKept 条（新→旧）。
	rec = doReq(t, h, "GET", "/api/notes", nil, nil, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Notes) != 2 || !strings.HasPrefix(list.Notes[0].Text, "xxx") {
		t.Fatalf("便签订正/环形异常：%d 条，首条 %.10q", len(list.Notes), list.Notes[0].Text)
	}
}

func TestInfoAdvertisesLimits(t *testing.T) {
	s := newTestServer(t)
	rec := doReq(t, s.handler(), "GET", "/api/info", nil, nil, "")
	if rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	var info map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info["upload"] != true || info["note"] != true {
		t.Fatalf("默认能力开关异常：%v", info)
	}
	if info["maxUploadText"] != humanBytes(DefaultMaxUploadBytes) {
		t.Fatalf("上限文案异常：%v", info["maxUploadText"])
	}
}

func jsonBody(t *testing.T, text string) string {
	t.Helper()
	b, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestHandlerTableMatchesRoutes 防漂移：路由表少一根都会被 httptest 抓到。
// 2026-12-14 去令牌后口径：每条路由裸访问必须"有业务响应"（非 404=路由在册、
// 非 401=门禁已退役），参数缺失的 400/404 属正常业务话术。
func TestAllAPIRoutesRouted(t *testing.T) {
	s := newTestServer(t)
	for _, r := range []struct{ method, target string }{
		{"GET", "/api/info"}, {"GET", "/api/list"}, {"GET", "/api/download"},
		{"POST", "/api/upload"}, {"POST", "/api/note"}, {"GET", "/api/notes"},
	} {
		req := httptest.NewRequest(r.method, r.target, strings.NewReader(""))
		rec := httptest.NewRecorder()
		s.handler().ServeHTTP(rec, req)
		if rec.Code == http.StatusUnauthorized {
			t.Errorf("%s %s = 401，门禁应已退役", r.method, r.target)
		}
		if rec.Code == http.StatusNotFound && r.target != "/api/download" {
			t.Errorf("%s %s = 404，路由漏装", r.method, r.target)
		}
	}
}
