package fileshare

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// newTestServer 造一个已装好假钟的服务器（不经 Start，专测处理面）。
func newTestServer(t *testing.T) *Server {
	t.Helper()
	s := New(Config{Port: -1, ShareDir: t.TempDir(), InboxDir: t.TempDir()})
	s.now = func() time.Time { return time.Date(2026, 12, 12, 9, 30, 5, 0, time.Local) }
	return s
}

// 2026-12-14 机主裁定去令牌：门禁整件退役，裸访问直接放行（历史 401 三通道
// 测试随之删除）；路径穿越等引擎侧三道检查不受影响，仍由 api_test 钉着。
func TestOpenAccess(t *testing.T) {
	s := newTestServer(t)
	h := s.handler()
	for _, target := range []string{"/", "/api/list?dir=", "/api/notes"} {
		rec := doReq(t, h, "GET", target, nil, nil, "")
		if rec.Code != 200 {
			t.Fatalf("%s 应放行，得 %d（体：%q）", target, rec.Code, rec.Body.String())
		}
	}
}

func TestIndexServesEmbeddedPage(t *testing.T) {
	s := newTestServer(t)
	rec := doReq(t, s.handler(), "GET", "/?token=t3stTok3n", nil, nil, "")
	if rec.Code != 200 {
		t.Fatalf("状态码 = %d（体：%q）", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("Content-Type = %q", ct)
	}
	if !strings.Contains(rec.Body.String(), "局域网快传") {
		t.Fatal("内嵌前端缺失")
	}
}

func TestStatusURLsAssembledByBackend(t *testing.T) {
	s := New(Config{Port: -1, ShareDir: t.TempDir(), HostHints: []string{"192.168.1.9", "192.168.1.9", "10.0.0.5"}})
	if err := s.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer s.Stop()
	st := s.Status()
	if len(st.URLs) != 2 {
		t.Fatalf("HostHints 应去重：%v", st.URLs)
	}
	wantPrefix := "http://10.0.0.5:" + strconv.Itoa(st.Port) + "/"
	if st.URLs[0] != wantPrefix {
		t.Fatalf("URL = %q, want %q", st.URLs[0], wantPrefix)
	}
	if !strings.HasPrefix(st.URLs[1], "http://192.168.1.9:") {
		t.Fatalf("URL 排序异常：%v", st.URLs)
	}
}

func TestDefaultHTTPPortDoesNotNeedATypedPort(t *testing.T) {
	s := New(Config{})
	if got := s.Config().Port; got != 80 {
		t.Fatalf("默认监听端口 = %d，要 80", got)
	}
	if got := accessURL("192.168.1.9", s.Config().Port); got != "http://192.168.1.9/" {
		t.Fatalf("默认端口的扫码地址 = %q", got)
	}
}

func TestStatusWithoutHostHintsFallsBackLocal(t *testing.T) {
	s := New(Config{Port: -1, ShareDir: t.TempDir()})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	st := s.Status()
	if len(st.URLs) != 1 || !strings.HasPrefix(st.URLs[0], "http://127.0.0.1:") {
		t.Fatalf("无网卡线索时应兜底本机地址：%v", st.URLs)
	}
}

func TestLifecycle(t *testing.T) {
	share := t.TempDir()
	s := New(Config{Port: -1, ShareDir: share})
	if err := s.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	st := s.Status()
	port := st.Port
	if port <= 0 {
		t.Fatalf("未取到实际端口：%d", port)
	}
	// 只绑 IPv4 且端口真被占住：再 tcp4 绑同端口必须失败。
	ln, err := net.Listen("tcp4", net.JoinHostPort("0.0.0.0", strconv.Itoa(port)))
	if err == nil {
		ln.Close()
		t.Fatalf("端口 %d 未真正占用（tcp4 可重复绑定）", port)
	}
	if !s.Running() {
		t.Fatal("Running 应为 true")
	}
	if err := s.Start(); err == nil || !strings.Contains(err.Error(), "已在运行") {
		t.Fatalf("重复 Start 应如实报错，得：%v", err)
	}
	// 同端口再起第二个：冲突如实报错，不静默换端口。
	other := New(Config{Port: port, ShareDir: share})
	if err := other.Start(); err == nil || !strings.Contains(err.Error(), "监听端口") {
		t.Fatalf("端口冲突应报错，得：%v", err)
	}
	if err := s.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if s.Running() {
		t.Fatal("Stop 后仍在运行")
	}
	// Stop 干净释放：同端口能再次起站。
	again := New(Config{Port: port, ShareDir: share})
	if err := again.Start(); err != nil {
		t.Fatalf("释放后重启失败：%v", err)
	}
	// 重启即换会话：新站照常可访问（无令牌，裸 URL 即达）。
	if !again.Running() {
		t.Fatal("重启后未运行")
	}
	if err := again.Stop(); err != nil {
		t.Fatalf("再 Stop: %v", err)
	}
	if err := again.Stop(); err == nil {
		t.Fatal("未运行时 Stop 应如实报错")
	}
}

func TestStartRejectsBadConfig(t *testing.T) {
	s := New(Config{Port: -1})
	if err := s.Start(); err == nil || !strings.Contains(err.Error(), "分享根目录") {
		t.Fatalf("空根目录应报错，得：%v", err)
	}
	// 根目录被普通文件占位：如实报错，不假装启动成功。
	file := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s2 := New(Config{Port: -1, ShareDir: file})
	if err := s2.Start(); err == nil {
		t.Fatal("根目录是文件时应报错")
	}
}

func TestEventsEmittedOnStartStop(t *testing.T) {
	var got []Event
	s := New(Config{Port: -1, ShareDir: t.TempDir()})
	s.now = func() time.Time { return time.Unix(1700000000, 0) }
	s.SetOnEvent(func(e Event) { got = append(got, e) })
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Kind != "start" || got[1].Kind != "stop" {
		t.Fatalf("事件序列 = %v", got)
	}
	if got[0].At.Unix() != 1700000000 || !strings.Contains(got[1].Text, "已释放") {
		t.Fatalf("事件文案/假钟异常：%v", got)
	}
}
