package fileshare

// 处理面：info / list / download / upload / note(s)。
// 所有响应文案（体积、时间）由后端格式化完毕，前端只做渲染；
// 所有入站字节流一律 LimitReader / MaxBytesReader 有界读取。

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// maxRequestJSON 便签/登录类 JSON 请求体的读取上限。
const maxRequestJSON = maxNoteBytes + 1024

// entry 目录条目（面向访客页；sizeText/timeText 已格式化）。
type entry struct {
	Name     string `json:"name"`
	Path     string `json:"path"` // URL 形态的根内相对路径（斜杠分隔）
	Dir      bool   `json:"dir"`
	Size     int64  `json:"size"` // 目录为 0
	SizeText string `json:"sizeText"`
	TimeText string `json:"timeText"`
}

func mkdirAll(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("目录不可用 %s：%w", dir, err)
	}
	return nil
}

// timeText 统一时间文案（后端算一次，界面/前端都不再排格式）。
func timeText(t time.Time) string { return t.Format("2006-01-02 15:04") }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// reject 统一的失败响应：纯文本短文案（访客页会原样展示）。
func reject(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(msg))
}

// handleInfo 访客页开场自检：能力开关与上限（后端算好文案，前端不换算）。
func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	cfg := s.snapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"shareName":     filepath.Base(cfg.ShareDir),
		"upload":        cfg.AllowUpload != nil && *cfg.AllowUpload,
		"note":          cfg.AllowNote != nil && *cfg.AllowNote,
		"maxUpload":     cfg.MaxUploadBytes,
		"maxUploadText": humanBytes(cfg.MaxUploadBytes),
	})
}

// handleList 列目录：根内相对路径 → 条目表（目录在前、名字升序）。
func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	cfg := s.snapshot()
	dir, err := resolveIn(cfg.ShareDir, r.URL.Query().Get("dir"))
	if err != nil {
		reject(w, http.StatusBadRequest, "非法路径")
		return
	}
	root, err := os.OpenRoot(cfg.ShareDir)
	if err != nil {
		reject(w, http.StatusNotFound, "分享目录不可用")
		return
	}
	defer root.Close()
	relPath, err := filepath.Rel(cfg.ShareDir, dir)
	if err != nil {
		reject(w, http.StatusBadRequest, "非法路径")
		return
	}
	list, err := fs.ReadDir(root.FS(), filepath.ToSlash(relPath))
	if err != nil {
		reject(w, http.StatusNotFound, "目录不可用")
		return
	}
	rel := filepath.ToSlash(relPath)
	if rel == "." {
		rel = ""
	}
	entries := make([]entry, 0, len(list))
	for _, it := range list {
		if strings.HasPrefix(it.Name(), ".") {
			continue // 隐藏点开头文件，少暴露内部账
		}
		fi, err := it.Info()
		var size int64
		if err != nil {
			continue // 半路消失的条目跳过，不让一个坏条目毁掉整页
		}
		mod := fi.ModTime()
		if !it.IsDir() {
			size = fi.Size()
		}
		relPath := it.Name()
		if rel != "" {
			relPath = rel + "/" + it.Name()
		}
		entries = append(entries, entry{
			Name: it.Name(), Path: relPath, Dir: it.IsDir(),
			Size: size, SizeText: humanBytes(size), TimeText: timeText(mod),
		})
	}
	slices.SortFunc(entries, func(a, b entry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	writeJSON(w, http.StatusOK, map[string]any{"dir": rel, "entries": entries})
}

// handleDownload 下载：经 http.ServeContent，天然支持 Range（断点续传）。
func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	cfg := s.snapshot()
	p, err := resolveIn(cfg.ShareDir, r.URL.Query().Get("path"))
	if err != nil {
		reject(w, http.StatusBadRequest, "非法路径")
		return
	}
	root, err := os.OpenRoot(cfg.ShareDir)
	if err != nil {
		reject(w, http.StatusNotFound, "分享目录不可用")
		return
	}
	defer root.Close()
	rel, err := filepath.Rel(cfg.ShareDir, p)
	if err != nil {
		reject(w, http.StatusBadRequest, "非法路径")
		return
	}
	f, err := root.Open(rel)
	if err != nil {
		reject(w, http.StatusNotFound, "文件不存在")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		reject(w, http.StatusNotFound, "文件不存在")
		return
	}
	if r.URL.Query().Get("preview") == "1" {
		serveImagePreview(w, r, f, fi)
		return
	}
	w.Header().Set("Content-Disposition", contentDisposition(fi.Name()))
	cw := &countWriter{ResponseWriter: w}
	http.ServeContent(cw, r, fi.Name(), fi.ModTime(), f)
	if r.Method == http.MethodGet && (cw.status == http.StatusOK || cw.status == http.StatusPartialContent) {
		s.record("down", 1, cw.n)
		s.emit(Event{Kind: "download", Text: fmt.Sprintf("下载 %s · %s · 来自 %s",
			fi.Name(), humanBytes(cw.n), clientIP(r.RemoteAddr))})
	}
}

// serveImagePreview only renders known raster formats inline, never active content.
func serveImagePreview(w http.ResponseWriter, r *http.Request, f *os.File, fi os.FileInfo) {
	var head [512]byte
	n, err := f.ReadAt(head[:], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		reject(w, http.StatusInternalServerError, "读取图片失败")
		return
	}
	contentType := http.DetectContentType(head[:n])
	switch contentType {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/bmp":
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
	default:
		reject(w, http.StatusUnsupportedMediaType, "该文件不支持图片预览")
	}
}

// countWriter records the response status and bytes written, including partial downloads.
type countWriter struct {
	http.ResponseWriter
	n      int64
	status int
}

func (c *countWriter) WriteHeader(status int) {
	c.status = status
	c.ResponseWriter.WriteHeader(status)
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.n += int64(n)
	return n, err
}

// contentDisposition 文件名含非 ASCII 时用 RFC 5987 的 filename*，兼顾手机浏览器。
func contentDisposition(name string) string {
	safe := strings.NewReplacer(`"`, "", "\r", "", "\n", "").Replace(name)
	d := `attachment; filename="` + safe + `"`
	if isASCII(safe) {
		return d
	}
	return d + `; filename*=UTF-8''` + encodeRFC5987(safe)
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func encodeRFC5987(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			strings.IndexByte("!#$&+-.^_`|~", c) >= 0 {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0xf])
		}
	}
	return b.String()
}

// handleUpload 多文件上传：流式 multipart（不把整包吃进内存），
// 逐部件限长——超单文件上限 413 并清掉半成品；文件名做安全收口后落到收件夹。
func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	cfg := s.snapshot()
	if cfg.AllowUpload == nil || !*cfg.AllowUpload {
		reject(w, http.StatusForbidden, "本机已关闭上传")
		return
	}
	// 整包粗闸： multipart 边距留 4 MiB 余量，超出由 MaxBytesReader 掐断。
	r.Body = http.MaxBytesReader(w, r.Body, cfg.MaxUploadBytes+(4<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		reject(w, http.StatusBadRequest, "上传请求不合法")
		return
	}
	type saved struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	var done []saved
	fail := func(code int, msg string) {
		if len(done) == 0 {
			reject(w, code, msg)
			return
		}
		writeJSON(w, code, map[string]any{"saved": done, "error": msg})
	}
	from := clientIP(r.RemoteAddr)
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if errors.Is(err, http.ErrMissingFile) {
				continue
			}
			fail(http.StatusRequestEntityTooLarge, "上传中断：请求体超限或格式错误")
			return
		}
		if part.FileName() == "" {
			continue // 纯表单字段忽略
		}
		name := trimBaseName(part.FileName())
		f, err := createInboxFile(cfg.InboxDir, name)
		if err != nil {
			fail(http.StatusInternalServerError, "收件夹不可写")
			return
		}
		dst := f.Name()
		// 有界读取：上限+1 字节，落进来超了就是超限。
		n, err := io.Copy(f, io.LimitReader(part, cfg.MaxUploadBytes+1))
		closeErr := f.Close()
		if err != nil || closeErr != nil {
			_ = os.Remove(dst)
			fail(http.StatusInternalServerError, "写入失败")
			return
		}
		if n > cfg.MaxUploadBytes {
			_ = os.Remove(dst)
			s.emit(Event{Kind: "reject", Text: fmt.Sprintf("拒绝上传 %s · 超过单文件上限 %s · 来自 %s",
				name, humanBytes(cfg.MaxUploadBytes), from)})
			fail(http.StatusRequestEntityTooLarge,
				fmt.Sprintf("单个文件不得超过 %s", humanBytes(cfg.MaxUploadBytes)))
			return
		}
		s.record("up", 1, n)
		s.emit(Event{Kind: "upload", Text: fmt.Sprintf("收到上传 %s · %s · 来自 %s · 已入收件夹",
			name, humanBytes(n), from)})
		done = append(done, saved{Name: filepath.Base(dst), Size: n})
	}
	if len(done) == 0 {
		reject(w, http.StatusBadRequest, "没有收到文件")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"saved": done})
}

// createInboxFile claims a unique name without replacing files from concurrent uploads.
func createInboxFile(dir, name string) (*os.File, error) {
	if err := mkdirAll(dir); err != nil {
		return nil, err
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := range 1000 {
		cand := name
		if i > 0 {
			cand = fmt.Sprintf("%s-%d%s", stem, i, ext)
		}
		p := filepath.Join(dir, cand)
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
		if !errors.Is(err, os.ErrExist) {
			return f, err
		}
	}
	return nil, errors.New("同名文件过多")
}

// handleNote 文本便签：POST 小 JSON（有界读取），入内存环形账并广播事件。
func (s *Server) handleNote(w http.ResponseWriter, r *http.Request) {
	cfg := s.snapshot()
	if cfg.AllowNote == nil || !*cfg.AllowNote {
		reject(w, http.StatusForbidden, "本机已关闭文本便签")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestJSON))
	if err != nil {
		reject(w, http.StatusBadRequest, "请求体不合法")
		return
	}
	if len(body) >= maxRequestJSON {
		reject(w, http.StatusRequestEntityTooLarge, "文本过大")
		return
	}
	var payload struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		reject(w, http.StatusBadRequest, "请求体不合法")
		return
	}
	text := strings.TrimSpace(payload.Text)
	if text == "" {
		reject(w, http.StatusBadRequest, "文本为空")
		return
	}
	if len(text) > maxNoteBytes {
		reject(w, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("单条文本不得超过 %d KB", maxNoteBytes/1024))
		return
	}
	at := s.now()
	note := Note{
		ID:       strconv.FormatInt(at.UnixNano(), 36),
		Text:     text,
		From:     clientIP(r.RemoteAddr),
		At:       at,
		TimeText: timeText(at),
	}
	s.addNote(note)
	s.emit(Event{Kind: "note", Text: fmt.Sprintf("收到文本 · %d 字符 · 来自 %s",
		len([]rune(text)), note.From)})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": note.ID, "timeText": note.TimeText})
}

// handleNotes 便签列表（新→旧，时间文案后端已格式化）。
func (s *Server) handleNotes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"notes": s.RecentNotes()})
}
