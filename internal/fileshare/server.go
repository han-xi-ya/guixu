package fileshare

// 传输站生命周期与路由骨架：Start/Stop 干净占放端口，handler 组装路由，
// Status 快照供启停卡搬运。处理面拆在 paths.go / api.go。

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	// 前端单文件内嵌（无 CDN、无框架），构建期进 exe。
	_ "embed"
)

//go:embed web/index.html
var indexHTML []byte

// shutdownGrace Stop 等待在途请求收尾的宽限；超时强关，不无限挂着"正在停止"。
const shutdownGrace = 3 * time.Second

// errNotRunning Stop 未启动的服务器时返回（如实报错，不假装成功）。
var errNotRunning = errors.New("传输站未在运行")

// Server 局域网 HTTP 文件与文本传输站。可重复 Start/Stop。
// 2026-12-14 机主裁定去令牌：安全边界=网络本身，同网段拿到地址即可读写。
type Server struct {
	mu  sync.Mutex
	cfg Config

	ln      net.Listener
	http    *http.Server
	started time.Time
	stats   Status // 累计账（Uploads/Downloads/Notes/Bytes*），停止后保留
	notes   []Note
	events  []Event
	onEvent func(Event)
	now     func() time.Time // 假钟注入口（测试用），生产为 time.Now
}

// New 创建传输站实例（不监听；Start 才占端口）。
func New(cfg Config) *Server {
	s := &Server{now: time.Now}
	s.applyConfig(cfg)
	return s
}

// applyConfig 收编配置零值到默认档（调用方持锁）。
func applyConfigLocked(cfg Config) Config {
	out := cfg
	if out.Port == 0 {
		out.Port = DefaultPort
	}
	if out.Port < 0 {
		out.Port = 0 // 交给系统分配随机高位端口
	}
	if out.MaxUploadBytes <= 0 {
		out.MaxUploadBytes = DefaultMaxUploadBytes
	}
	if out.InboxDir == "" && out.ShareDir != "" {
		out.InboxDir = filepath.Join(out.ShareDir, "inbox")
	}
	if out.AllowUpload == nil {
		t := true
		out.AllowUpload = &t
	}
	if out.AllowNote == nil {
		t := true
		out.AllowNote = &t
	}
	return out
}

func (s *Server) applyConfig(cfg Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = applyConfigLocked(cfg)
}

// SetConfig 更新配置：端口与目录在下一次 Start 起生效（运行中改端口不换监听），
// HostHints 即时反映到 Status 的 URL 表。
func (s *Server) SetConfig(cfg Config) { s.applyConfig(cfg) }

// SetOnEvent 注入传输事件回调（界面日志用）；传 nil 撤掉。
// 回调在 HTTP 工作协程里被调用，界面侧自行折回窗口线程。
func (s *Server) SetOnEvent(fn func(Event)) {
	s.mu.Lock()
	s.onEvent = fn
	s.mu.Unlock()
}

// SetHostHints 运行期更新本机局域网 IPv4 列表（访问 URL 随之重拼）。
func (s *Server) SetHostHints(addrs []string) {
	s.mu.Lock()
	s.cfg.HostHints = addrs
	s.mu.Unlock()
}

// Config 返回当前配置副本。
func (s *Server) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// Start 监听 tcp4 的 0.0.0.0:端口（只绑 IPv4，局域网语义不外溢到 IPv6）。
// 端口被占、目录不合法都如实报错回来，绝不静默换端口或假装成功。
func (s *Server) Start() error {
	s.mu.Lock()
	if s.ln != nil {
		s.mu.Unlock()
		return errors.New("传输站已在运行，请先停止")
	}
	cfg := s.cfg
	s.mu.Unlock()

	if strings.TrimSpace(cfg.ShareDir) == "" {
		return errors.New("请先填写分享根目录")
	}
	if err := ensureDirs(cfg.ShareDir, cfg.InboxDir); err != nil {
		return err
	}
	// 只绑 IPv4：tcp4 + 0.0.0.0，端口冲突立刻从 Listen 报错回来。
	ln, err := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", cfg.Port))
	if err != nil {
		return fmt.Errorf("监听端口 %d 失败（可能被占用）：%w", cfg.Port, err)
	}
	port := ln.Addr().(*net.TCPAddr).Port

	s.mu.Lock()
	s.ln = ln
	s.started = s.now()
	s.http = &http.Server{
		Handler:           s.handler(),
		ReadHeaderTimeout: 15 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          log.New(io.Discard, "", 0), // 访客噪声不进归墟自身日志
	}
	httpSrv := s.http
	s.mu.Unlock()

	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.emit(Event{Kind: "error", Text: "传输站异常：" + err.Error()})
		}
	}()
	s.emit(Event{Kind: "start", Text: fmt.Sprintf("传输站已启动 · 端口 %d · 根目录 %s", port, cfg.ShareDir)})
	return nil
}

// Stop 优雅关闭并释放端口：先拒新连接，给在途传输 grace 宽限，超时强关。
func (s *Server) Stop() error {
	s.mu.Lock()
	httpSrv, ln := s.http, s.ln
	s.ln, s.http = nil, nil
	s.started = time.Time{}
	port := s.cfg.Port
	s.mu.Unlock()

	if ln == nil {
		return errNotRunning
	}
	ctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	err := httpSrv.Shutdown(ctx)
	_ = ln.Close() // Shutdown 已关监听口，这里兜底确保端口干净释放
	if errors.Is(err, context.DeadlineExceeded) {
		// 有传输没收尾：强关后端口照样释放，不算失败。
		httpSrv.Close()
		err = nil
	}
	s.emit(Event{Kind: "stop", Text: fmt.Sprintf("传输站已停止 · 端口 %d 已释放", port)})
	return err
}

// Running 报告是否在监听。
func (s *Server) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ln != nil
}

// Status 运行态快照：访问 URL 与体积文案都在后端拼好，页面零换算。
func (s *Server) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.stats
	st.ShareDir, st.InboxDir = s.cfg.ShareDir, s.cfg.InboxDir
	st.Notes = len(s.notes)
	st.BytesUpText = humanBytes(st.BytesUp)
	st.BytesDownText = humanBytes(st.BytesDown)
	if s.ln == nil {
		st.Running = false
		st.Port, st.URLs, st.StartedAt = 0, nil, time.Time{}
		return st
	}
	st.Running = true
	st.Port = s.ln.Addr().(*net.TCPAddr).Port
	st.StartedAt = s.started
	hosts := slices.Clone(s.cfg.HostHints)
	slices.Sort(hosts)
	hosts = slices.Compact(hosts)
	if len(hosts) == 0 {
		hosts = []string{"127.0.0.1"} // 没有可用局域网网卡时至少本机可验
	}
	st.URLs = make([]string, 0, len(hosts))
	for _, h := range hosts {
		st.URLs = append(st.URLs, accessURL(h, st.Port))
	}
	return st
}

func accessURL(host string, port int) string {
	if port == 80 {
		return "http://" + host + "/"
	}
	return fmt.Sprintf("http://%s:%d/", host, port)
}

// RecentNotes 返回最近便签（新→旧），时间文案已由后端格式化。
func (s *Server) RecentNotes() []Note {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.notes)
}

// RecentEvents 返回最近传输事件（新→旧），供界面日志回看补底。
func (s *Server) RecentEvents() []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Event, len(s.events))
	for i, e := range s.events {
		out[i] = e
	}
	return out
}

// handler 组装处理链。Start 与测试共用，避免路由表两处维护。
// 2026-12-14 机主裁定：局域网分享不带访问令牌——同网段拿到地址即可读写，
// 安全边界就是网络本身（页面话术如实提醒"用完请停止"）。
func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", s.handleIndex)
	mux.HandleFunc("GET /api/info", s.handleInfo)
	mux.HandleFunc("GET /api/list", s.handleList)
	mux.HandleFunc("GET /api/download", s.handleDownload)
	mux.HandleFunc("POST /api/upload", s.handleUpload)
	mux.HandleFunc("POST /api/note", s.handleNote)
	mux.HandleFunc("GET /api/notes", s.handleNotes)
	return mux
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(indexHTML)
}

// snapshot 持锁取配置副本，避免运行期热更新与 handler 无锁读打架。
func (s *Server) snapshot() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// record 累计传输账本（bytes 可为 0）。dir 取 "up"/"down"。
func (s *Server) record(dir string, files, bytes int64) {
	s.mu.Lock()
	if dir == "up" {
		s.stats.Uploads += int(files)
		s.stats.BytesUp += bytes
	} else {
		s.stats.Downloads += int(files)
		s.stats.BytesDown += bytes
	}
	s.mu.Unlock()
}

// addNote 入列一条便签（新→旧环形保留 maxNotesKept 条）。
func (s *Server) addNote(n Note) {
	s.mu.Lock()
	s.notes = append([]Note{n}, s.notes...)
	if len(s.notes) > maxNotesKept {
		s.notes = s.notes[:maxNotesKept]
	}
	s.mu.Unlock()
}

// emit 记一条事件：进环形缓冲，再转投外部回调。
func (s *Server) emit(e Event) {
	if e.At.IsZero() {
		e.At = s.now()
	}
	s.mu.Lock()
	s.events = append(s.events, e)
	if len(s.events) > maxEventsKept {
		s.events = append(s.events[:0], s.events[len(s.events)-maxEventsKept:]...)
	}
	cb := s.onEvent
	s.mu.Unlock()
	if cb != nil {
		cb(e)
	}
}
