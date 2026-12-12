package wechat

// qrbinding_test.go 钉死扫码绑定链路的三处协议要点：
// 画码载荷取 ScanContent（qrcode_img_content 优先）、状态词表拼写、
// scaned_but_redirect 的轮询主机切换与终态清理。

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestScanContentPriority(t *testing.T) {
	cases := []struct {
		name string
		info *QRInfo
		want string
	}{
		{"绑定链接优先", &QRInfo{QRCode: "tok123", QRCodeURL: "https://liteapp.weixin.qq.com/q/abc?qrcode=tok123&bot_type=3"}, "https://liteapp.weixin.qq.com/q/abc?qrcode=tok123&bot_type=3"},
		{"空回退 token", &QRInfo{QRCode: "tok123"}, "tok123"},
		{"空白视同空", &QRInfo{QRCode: "tok123", QRCodeURL: "  \t "}, "tok123"},
		{"双空回空", &QRInfo{}, ""},
		{"nil 安全", nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.info.ScanContent(); got != tc.want {
				t.Errorf("ScanContent()=%q 期望 %q", got, tc.want)
			}
		})
	}
}

func TestQRStatusVocabularySpelling(t *testing.T) {
	// 拼写以服务端实测/官方文档为准：scaned 不是 scanned。
	want := map[string]string{
		"wait":                QRStatusWait,
		"scaned":              QRStatusScaned,
		"confirmed":           QRStatusConfirmed,
		"expired":             QRStatusExpired,
		"scaned_but_redirect": QRStatusScanedRedirect,
		"binded_redirect":     QRStatusBindedRedirect,
		"verify_code_blocked": QRStatusVerifyCodeBlocked,
	}
	for wire, constant := range want {
		if constant != wire {
			t.Errorf("词表常量 %q != 服务端原词 %q", constant, wire)
		}
	}
	pin := []struct {
		status string
		need   bool
	}{
		{"need_verifycode", true},
		{"confirmed_but_need_verifycode", true},
		{"confirmed", false},
		{"scaned", false},
		{"", false},
	}
	for _, tc := range pin {
		if got := QRStatusNeedsVerifyCode(tc.status); got != tc.need {
			t.Errorf("QRStatusNeedsVerifyCode(%q)=%v 期望 %v", tc.status, got, tc.need)
		}
	}
}

func TestPollQRStatusOnWireContract(t *testing.T) {
	cases := []struct {
		name      string
		body      string
		wantErr   string // 非空则断言错误包含之
		wantStat  string
		wantMsg   string
		wantRdirt string
	}{
		{"正常 scaned", `{"ret":0,"status":"scaned"}`, "", QRStatusScaned, "", ""},
		{"ret 非零无状态词须报错", `{"ret":40001,"errmsg":"boom"}`, "ret=40001", "", "", ""},
		{"ret 与 status 共存从 status", `{"ret":5,"status":"wait","errmsg":"x"}`, "", QRStatusWait, "x", ""},
		{"重定向词带主机", `{"ret":0,"status":"scaned_but_redirect","redirect_host":"10.1.2.3"}`, "", QRStatusScanedRedirect, "", "10.1.2.3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			c := NewClient(server.URL)
			res, err := c.PollQRStatusOn(context.Background(), "", "qr-x")
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err=%v 期望包含 %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("意外错误：%v", err)
			}
			if res.Status != tc.wantStat {
				t.Errorf("Status=%q 期望 %q", res.Status, tc.wantStat)
			}
			if res.Message != tc.wantMsg {
				t.Errorf("Message=%q 期望 %q", res.Message, tc.wantMsg)
			}
			if res.RedirectHost != tc.wantRdirt {
				t.Errorf("RedirectHost=%q 期望 %q", res.RedirectHost, tc.wantRdirt)
			}
		})
	}
}

func TestCheckQRStatusFollowsRedirectAndBooks(t *testing.T) {
	var hitA, hitB int32
	// B（重定向目标）：confirmed 带全套凭证
	serverB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&hitB, 1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ret":0,"status":"confirmed","bot_token":"tok-B","ilink_bot_id":"bot-B","ilink_user_id":"user-B","baseurl":""}`)
	}))
	defer serverB.Close()
	// A（默认端点）：第一轮打 scaned_but_redirect，redirect_host 指向 B
	serverA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&hitA, 1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ret":0,"status":"scaned_but_redirect","redirect_host":"`+serverB.URL+`"}`)
	}))
	defer serverA.Close()

	store := NewStore(filepath.Join(t.TempDir(), "wechat.json"))
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, t.TempDir())
	defer svc.StopAll()
	svc.defaultClient = NewClient(serverA.URL)

	res, err := svc.CheckQRStatus("qr-flow", "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != QRStatusScanedRedirect {
		t.Fatalf("第一轮状态=%q 期望 %q", res.Status, QRStatusScanedRedirect)
	}

	res, err = svc.CheckQRStatus("qr-flow", "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != QRStatusConfirmed {
		t.Fatalf("第二轮状态=%q 期望 confirmed（应打到 B）", res.Status)
	}
	if atomic.LoadInt32(&hitB) == 0 {
		t.Fatal("重定向后轮询没有切到 B 主机")
	}
	if atomic.LoadInt32(&hitA) != 1 {
		t.Errorf("A 被打了 %d 次，重定向后不应再回访 A", hitA)
	}
	if _, ok := store.AccountByID("bot-B"); !ok {
		t.Fatal("confirmed 后账号未入账")
	}
	svc.qrMu.Lock()
	n := len(svc.qrPollBase)
	svc.qrMu.Unlock()
	if n != 0 {
		t.Errorf("终态后重定向记录未清理：%v", svc.qrPollBase)
	}
}

func TestCheckQRStatusConfirmedWithoutCredsIsError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ret":0,"status":"confirmed","ilink_bot_id":"bot-N"}`) // 缺 bot_token
	}))
	defer server.Close()

	store := NewStore(filepath.Join(t.TempDir(), "wechat.json"))
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, t.TempDir())
	defer svc.StopAll()
	svc.defaultClient = NewClient(server.URL)

	res, err := svc.CheckQRStatus("qr-n", "")
	if err == nil || !strings.Contains(err.Error(), "bot_token") {
		t.Fatalf("缺凭证的 confirmed 必须如实报错，得 err=%v", err)
	}
	if res == nil || res.Status != QRStatusConfirmed {
		t.Errorf("状态仍需原样回传，得 %+v", res)
	}
	if accs, _ := store.Accounts(); len(accs) != 0 {
		t.Errorf("不落半套账，得 %+v", accs)
	}
}
