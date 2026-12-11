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

// newTestServer 造一个已装好假钟与固定 token 的服务器（不经 Start，专测处理面）。
func newTestServer(t *testing.T) *Server {
	t.Helper()
	s := New(Config{Port: -1, ShareDir: t.TempDir(), InboxDir: t.TempDir()})
	s.token = "t3stTok3n"
	s.now = func() time.Time { return time.Date(2026, 12, 12, 9, 30, 5, 0, time.Local) }
	return s
}

func TestAuthGate(t *testing.T) {
	s := newTestServer(t)
	h := s.handler()
	tests := []struct {
		name   string
		target string
		header map[string]string
		cookie string
		want   int
	}{
		{"裸访问被拒", "/api/list?dir=", nil, "", 401},
		{"无 token 的首页也被拒", "/", nil, "", 401},
		{"错误 token", "/api/list?token=wrong", nil, "", 401},
		{"查询参数带 token", "/api/list?token=t3stTok3n", nil, "", 200},
		{"Bearer 通道", "/api/list", map[string]string{"Authorization": "Bearer t3stTok3n"}, "", 200},
		{"会话 Cookie 通道", "/api/list", nil, "gxfs_session=t3stTok3n", 200},
		{"错误 Cookie", "/api/list", nil, "gxfs_session=nope", 401},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := doReq(t, h, "GET", tc.target, tc.header, nil, tc.cookie)
			if rec.Code != tc.want {
				t.Fatalf("状态码 = %d, want %d（体：%q）", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestDenyIsAudited(t *testing.T) {
	s := newTestServer(t)
	doReq(t, s.handler(), "GET", "/api/list", nil, nil, "")
	events := s.RecentEvents()
	if len(events) == 0 || events[len(events)-1].Kind != "deny" ||
		!strings.Contains(events[len(events)-1].Text, "/api/list") {
		t.Fatalf("未授权访问应记审计事件，得 %v", events)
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
	if c := rec.Header().Get("Set-Cookie"); !strings.Contains(c, "gxfs_session=t3stTok3n") ||
		!strings.Contains(c, "HttpOnly") {
		t.Fatalf("首访未签发会话 Cookie：%q", c)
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
	wantPrefix := "http://10.0.0.5:" + strconv.Itoa(st.Port) + "/?token=" + st.Token
	if st.URLs[0] != wantPrefix {
		t.Fatalf("URL = %q, want %q", st.URLs[0], wantPrefix)
	}
	if !strings.HasPrefix(st.URLs[1], "http://192.168.1.9:") {
		t.Fatalf("URL 排序异常：%v", st.URLs)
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
	// 重启换发新 token（一次性会话语义）。
	if again.Status().Token == st.Token {
		t.Fatal("重启后 token 未更新")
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
