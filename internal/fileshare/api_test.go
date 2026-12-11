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

func (s *Server) withToken(target string) string {
	sep := "?"
	if strings.Contains(target, "?") {
		sep = "&"
	}
	return target + sep + "token=" + s.currentToken()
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
	rec := doReq(t, s.handler(), "GET", s.withToken("/api/list?dir="), nil, nil, "")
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
	rec = doReq(t, s.handler(), "GET", s.withToken("/api/list?dir=docs"), nil, nil, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Entries) != 1 || out.Entries[0].Path != "docs/a.txt" ||
		out.Entries[0].SizeText != humanBytes(int64(len(body))) {
		t.Fatalf("子目录条目异常：%+v", out.Entries)
	}

	// 下载：整取与 Range 断点。
	rec = doReq(t, s.handler(), "GET", s.withToken("/api/download?path=docs/a.txt"), nil, nil, "")
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), body) {
		t.Fatalf("下载 = %d/%q", rec.Code, rec.Body.String())
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "a.txt") {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	rec = doReq(t, s.handler(), "GET", s.withToken("/api/download?path=docs%2Fa.txt"),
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
	rec = doReq(t, s.handler(), "GET", s.withToken("/api/download?path=../outside.bin"), nil, nil, "")
	if rec.Code != 400 {
		t.Fatalf("穿越下载 = %d, want 400", rec.Code)
	}
	// 目录不可当文件下载。
	rec = doReq(t, s.handler(), "GET", s.withToken("/api/download?path=docs"), nil, nil, "")
	if rec.Code != 404 {
		t.Fatalf("下载目录 = %d, want 404", rec.Code)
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
	rec := doReq(t, s.handler(), "POST", s.withToken("/api/upload"), map[string]string{"Content-Type": ct}, bd.Bytes(), "")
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
	req := httptest.NewRequest("POST", s.withToken("/api/upload"), bd)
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
	rec = doReq(t, s.handler(), "POST", s.withToken("/api/upload"), map[string]string{"Content-Type": ct}, bd.Bytes(), "")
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
	rec := doReq(t, s.handler(), "POST", s.withToken("/api/upload"), map[string]string{"Content-Type": ct}, bd.Bytes(), "")
	if rec.Code != 403 {
		t.Fatalf("关闭上传后 = %d, want 403", rec.Code)
	}
}

func TestNoteRoundTrip(t *testing.T) {
	s := newTestServer(t)
	h := s.handler()

	// 发一条（含换行与中文）。
	text := "第一行\n第二行 · 链接 https://example.invalid/x?a=1"
	rec := doReq(t, h, "POST", s.withToken("/api/note"),
		map[string]string{"Content-Type": "application/json"}, []byte(jsonBody(t, text)), "")
	if rec.Code != 200 {
		t.Fatalf("发便签 = %d/%q", rec.Code, rec.Body.String())
	}

	// 即时可见：列表带后端格式化时间（假钟）与来源。
	rec = doReq(t, h, "GET", s.withToken("/api/notes"), nil, nil, "")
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
	rec = doReq(t, h, "POST", s.withToken("/api/note"), map[string]string{"Content-Type": "application/json"},
		[]byte(`{"text":"   "}`), "")
	if rec.Code != 400 {
		t.Fatalf("空文本 = %d, want 400", rec.Code)
	}
	rec = doReq(t, h, "POST", s.withToken("/api/note"), map[string]string{"Content-Type": "application/json"},
		[]byte(jsonBody(t, strings.Repeat("长", (maxNoteBytes/3)+8))), "")
	if rec.Code != 413 {
		t.Fatalf("超长文本 = %d, want 413", rec.Code)
	}
	rec = doReq(t, h, "POST", s.withToken("/api/note"), map[string]string{"Content-Type": "application/json"},
		[]byte(jsonBody(t, strings.Repeat("x", maxNoteBytes))), "")
	if rec.Code != 200 {
		t.Fatalf("恰达上限的文本 = %d/%q, want 200", rec.Code, rec.Body.String())
	}
	// 环形账只留最近 maxNotesKept 条（新→旧）。
	rec = doReq(t, h, "GET", s.withToken("/api/notes"), nil, nil, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Notes) != 2 || !strings.HasPrefix(list.Notes[0].Text, "xxx") {
		t.Fatalf("便签订正/环形异常：%d 条，首条 %.10q", len(list.Notes), list.Notes[0].Text)
	}
}

func TestInfoAdvertisesLimits(t *testing.T) {
	s := newTestServer(t)
	rec := doReq(t, s.handler(), "GET", s.withToken("/api/info"), nil, nil, "")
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

// TestHandlerTableMatchesRoutes 防漂移：路由表少一根都会被 httptest 404 抓到，
// 这里显式点名每条路由的裸 401 语义（未带 token 一律门禁挡下）。
func TestAllAPIRoutesGated(t *testing.T) {
	s := newTestServer(t)
	for _, r := range []struct{ method, target string }{
		{"GET", "/api/info"}, {"GET", "/api/list"}, {"GET", "/api/download"},
		{"POST", "/api/upload"}, {"POST", "/api/note"}, {"GET", "/api/notes"},
	} {
		req := httptest.NewRequest(r.method, r.target, strings.NewReader(""))
		rec := httptest.NewRecorder()
		s.handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s = %d, want 401（门禁漏风）", r.method, r.target, rec.Code)
		}
	}
}
