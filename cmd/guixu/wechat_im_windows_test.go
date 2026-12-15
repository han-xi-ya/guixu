package main

// wechat_im_windows_test.go 用假网关驱动「微信 ClawBot」IM 工作台全流程出图：
// 空态直达 → 扫码模态（等待/已扫/过期换码/连不上/绑定成功）→ 双栏工作台
// （气泡流、chips、监听开关、草稿条、发送中/失败/重试、⋯ 菜单、就地重命名、
// 目标用户内联编辑、解绑确认闸），两档宽度 × ≥8 态存 artifacts/speedtest
// （GUIXU_FRAME_DIR 门控出图，断言常跑）。网络全部指向 httptest 假端点，
// 零真出网、零真实副作用。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	wx "guixu/internal/wechat"
)

// fakeWechatGate 是假 iLink 网关：二维码状态按 token 剧本回放，
// getupdates 首轮撒料后挂起（长轮询语义），发送/上传可开关失败。
type fakeWechatGate struct {
	mu         sync.Mutex
	srv        *httptest.Server
	qrSeq      int
	status     map[string][]string // token → 状态 JSON 序列（末项粘住）
	statusFail map[string]int      // token → 前 N 次直接 500
	updates    []string            // getupdates 的排队回执（取完即挂起）
	sendFails  bool
}

func newFakeWechatGate(t *testing.T) *fakeWechatGate {
	t.Helper()
	g := &fakeWechatGate{status: map[string][]string{}, statusFail: map[string]int{}}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/ilink/bot/get_bot_qrcode":
			g.mu.Lock()
			g.qrSeq++
			tok := fmt.Sprintf("FAKE-QR-%d", g.qrSeq)
			g.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ret": 0, "qrcode": tok,
				"qrcode_img_content": "https://fake.example/q?token=" + tok,
			})
		case "/ilink/bot/get_qrcode_status":
			tok := r.URL.Query().Get("qrcode")
			g.mu.Lock()
			defer g.mu.Unlock()
			if g.statusFail[tok] > 0 {
				g.statusFail[tok]--
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"ret": 500, "errmsg": "fake upstream down"})
				return
			}
			seq := g.status[tok]
			body := `{"ret":0,"status":"wait"}`
			if len(seq) > 0 {
				body = seq[0]
				if len(seq) > 1 {
					g.status[tok] = seq[1:]
				}
			}
			_, _ = w.Write([]byte(body))
		case "/ilink/bot/getupdates":
			g.mu.Lock()
			if len(g.updates) > 0 {
				body := g.updates[0]
				g.updates = g.updates[1:]
				g.mu.Unlock()
				_, _ = w.Write([]byte(body))
				return
			}
			g.mu.Unlock()
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0, "msgs": []any{}})
		case "/ilink/bot/getuploadurl":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ret": 0, "upload_full_url": g.srv.URL + "/upload",
			})
		case "/upload":
			w.Header().Set("x-encrypted-param", "FAKE-EP")
			_, _ = w.Write([]byte(`{"ret":0}`))
		case "/ilink/bot/sendmessage":
			g.mu.Lock()
			fails := g.sendFails
			g.mu.Unlock()
			if fails {
				_ = json.NewEncoder(w).Encode(map[string]any{"ret": -2, "errmsg": "prepare failed"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(func() {
		// keep-alive 空闲连接会卡 httptest.Close 五秒：先掐连接再关闸。
		g.srv.CloseClientConnections()
		g.srv.Close()
	})
	return g
}

func (g *fakeWechatGate) script(token string, states ...string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.status[token] = states
}

func (g *fakeWechatGate) failNext(token string, n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.statusFail[token] = n
}

func (g *fakeWechatGate) queueUpdates(body string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.updates = append(g.updates, body)
}

func (g *fakeWechatGate) setSendFails(v bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sendFails = v
}

// imFrame 是出图测试的画框助手：paint 轮询等词、按标签点击、门控截图。
type imFrame struct {
	t *testing.T
	s *headless.Session
	d *app.Driver
	w int
	h int
}

func (f *imFrame) pump() app.Snapshot {
	f.t.Helper()
	if err := f.d.Paint(); err != nil {
		f.t.Fatal(err)
	}
	// headless 的后台 Post 回执与弹窗淡入过渡都挂在驱动虚拟钟上：
	// 每帧推 30ms，页面协程的回执才会落屏、遮罩才会显形。
	if err := f.s.Wait(30 * time.Millisecond); err != nil {
		f.t.Fatal(err)
	}
	if err := f.d.Paint(); err != nil {
		f.t.Fatal(err)
	}
	return f.d.Snapshot()
}

func (f *imFrame) see(word string) {
	f.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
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
			f.t.Fatalf("屏面始终没有「%s」（宽 %d）：\n%s", word, f.w, strings.Join(all, "\n"))
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func (f *imFrame) click(label string) {
	f.t.Helper()
	f.clickN(label, 1)
}

func (f *imFrame) clickN(label string, n int) {
	f.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		snap := f.pump()
		i := 0
		for _, h := range snap.Hits {
			if h.Label != label || h.Disabled {
				continue
			}
			i++
			if i == n {
				if err := f.d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
					f.t.Fatal(err)
				}
				f.pump()
				return
			}
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("找不到可点目标「%s」第 %d 个（宽 %d）", label, n, f.w)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

// wheel 在消息流中部打一把滚轮（负数上翻、正数下滚）。先 Move 再 Scroll：
// headless 把滚轮投递给指针当前所在区域，前面的点击可能把指针留在输入条上。
func (f *imFrame) wheel(dy float32) {
	f.t.Helper()
	x, y := float32(f.w)*0.6, float32(f.h)*0.62
	if err := f.d.Move(x, y); err != nil {
		f.t.Fatal(err)
	}
	if err := f.d.Scroll(gfx.ScrollEvent{X: x, Y: y, DeltaY: dy, Precise: true}); err != nil {
		f.t.Fatal(err)
	}
	f.pump()
}

// seeScrolled 沿消息流按 dy 步进滚动直到词上屏：窄档视口可能比单条气泡还短。
func (f *imFrame) seeScrolled(word string, dy float32) {
	f.t.Helper()
	for range 14 {
		snap := f.pump()
		for _, l := range snap.Labels {
			if strings.Contains(l.Value, word) {
				return
			}
		}
		f.wheel(dy)
	}
	f.t.Fatalf("消息流滚遍也找不到「%s」（宽 %d）", word, f.w)
}

func (f *imFrame) gone(word string) {
	f.t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	for {
		snap := f.pump()
		ok := true
		for _, l := range snap.Labels {
			if strings.Contains(l.Value, word) {
				ok = false
				break
			}
		}
		if ok {
			return
		}
		if time.Now().After(deadline) {
			var all []string
			for _, l := range f.pump().Labels {
				all = append(all, l.Value)
			}
			f.t.Fatalf("「%s」到点还赖在屏上：\n%s", word, strings.Join(all, "\n"))
		}
		time.Sleep(15 * time.Millisecond)
		_ = f.s.Wait(50 * time.Millisecond)
	}
}

func (f *imFrame) shot(state string) {
	f.t.Helper()
	dir := os.Getenv("GUIXU_FRAME_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatal(err)
	}
	// 弹窗/浮层有淡入过渡：pump 已推钟，这里再静置一拍让过渡走完、轮询走到下一幕。
	time.Sleep(300 * time.Millisecond)
	f.pump()
	name := fmt.Sprintf("O-wechat-%s-%d.png", state, f.w)
	if err := f.s.Screenshot(filepath.Join(dir, name)); err != nil {
		f.t.Fatal(err)
	}
}

// TestWechatIMStates 假网关驱动双档全流程：截图 + 关键态断言。
func TestWechatIMStates(t *testing.T) {
	for _, w := range []int{1080, 640} {
		t.Run(fmt.Sprintf("w%d", w), func(t *testing.T) {
			h := w
			if w < 700 {
				h = 440
			} else {
				h = 720
			}
			runIMBind(t, w, h)
			runIMWorkbench(t, w, h)
		})
	}
}

// openIMPage 起一页独立 wechat 工作台（假网关服务，不 Start）。
func openIMPage(t *testing.T, w, h int, svc *wx.Service) *imFrame {
	t.Helper()
	inv := new(app.Invalidator)
	view := wechatPage(inv, svc)
	page := ui.NewPage(ui.PageConfig{Invalidator: inv, View: func(c ui.C) {
		ui.Column(c).Fill().Pad(12).Background(c.Theme().Background).Children(func() { view(c) })
	}})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: w, Height: h}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return &imFrame{t: t, s: s, d: s.Driver(), w: w, h: h}
}

func runIMBind(t *testing.T, w, h int) {
	gate := newFakeWechatGate(t)
	root := t.TempDir()
	storePath := filepath.Join(root, "wechat.json")
	// 空账时服务默认打真端点：先埋一枚指向假网关的过路账号定住 defaultClient，
	// 再删除——页面开画时仍是空态，网络全落假端点（零真出网红线）。
	seed := fmt.Sprintf(`{"accounts":[{"id":"seed","remarkName":"seed","botToken":"x","baseUrl":%q}]}`, gate.srv.URL)
	if err := os.WriteFile(storePath, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := wx.NewService(wx.NewStore(storePath), filepath.Join(root, "wx"))
	defer svc.StopAll()
	if err := svc.DeleteAccount("seed"); err != nil {
		t.Fatal(err)
	}

	// 剧本：QR-1 等待→已扫→过期；过期自动换码出 QR-2 → 已扫→绑定成功。
	gate.script("FAKE-QR-1",
		`{"ret":0,"status":"wait"}`,
		`{"ret":0,"status":"scaned"}`,
		`{"ret":0,"status":"expired"}`,
	)
	gate.script("FAKE-QR-2",
		`{"ret":0,"status":"scaned"}`,
		`{"ret":0,"status":"confirmed","bot_token":"BT-2","ilink_bot_id":"BOT-2","ilink_user_id":"U-2"}`,
	)
	f := openIMPage(t, w, h, svc)
	f.see("还没有账号")
	f.see("扫描绑定新账号")
	f.shot("empty")

	// 空态大按钮直达：一点即开模态并开始取码。
	f.click("扫描绑定新账号")
	f.see("扫描绑定微信 ClawBot")
	f.see("等待扫码")
	f.see("预计剩余")
	f.shot("modal-wait")

	f.see("已扫码 · 待手机确认")
	f.shot("modal-scaned")

	f.see("二维码已过期，稍候自动换码（第 1/3 次）")
	f.shot("modal-expired")

	f.see("绑定成功")
	f.shot("modal-bound")
	f.see("🎉 绑定成功，请手机端发一条消息激活会话")
	// 成功 800ms 自动关窗，选中新账号：关窗后才拍「bound」定妆照。
	f.gone("扫描绑定微信 ClawBot")
	f.shot("bound")

	// 连错三次明说「连接不上」：QR-3 的状态接口连挂 500。
	bindLabel := "扫描绑定新账号"
	if w < wechatWideWindow {
		bindLabel = "+ 扫描绑定" // 窄档再入口在 chips 行
	}
	gate.failNext("FAKE-QR-3", 4)
	f.click(bindLabel)
	f.see("连接不上")
	f.see("出错")
	f.shot("modal-fail")
	f.click("关闭")
	// 关窗不留二维码现场：淡出落定后模态词整体消失。
	f.gone("连接不上")
}

func runIMWorkbench(t *testing.T, w, h int) {
	gate := newFakeWechatGate(t)
	root := t.TempDir()
	storePath := filepath.Join(root, "wechat.json")
	base := gate.srv.URL
	stale := time.Now().Add(-30 * time.Hour).Format("2006-01-02 15:04:05")
	now := time.Now().Format("2006-01-02 15:04:05")
	doc := map[string]any{"accounts": []map[string]any{
		{"id": "accA1", "remarkName": "告警通知号", "botToken": "BT1", "ilinkBotId": "BOT-1",
			"ilinkUserId": "U-owner", "contextToken": "CTX-1", "contextTokenUpdatedAt": stale,
			"targetUserId": "wxid_target1", "baseUrl": base, "createdAt": now},
		{"id": "accA2", "remarkName": "家用助手", "botToken": "BT2", "ilinkBotId": "BOT-2b",
			"ilinkUserId": "U-home", "contextToken": "", "contextTokenUpdatedAt": "",
			"targetUserId": "", "baseUrl": base, "createdAt": now},
	}}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(storePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	svc := wx.NewService(wx.NewStore(storePath), filepath.Join(root, "wx"))
	defer svc.StopAll()

	// 一轮 getupdates：文字 + 图片 + 文件 + 坏附件，全走服务真链路落进消息流。
	gate.queueUpdates(`{"ret":0,"get_updates_buf":"buf-1","msgs":[{"from_user_id":"wxid_target1","context_token":"CTX-2","item_list":[` +
		`{"type":1,"text_item":{"text":"3 号机 CPU 过热，请处理"}},` +
		`{"type":2,"image_item":{"media":{"encrypt_query_param":"EP-IMG","aes_key":"QUJD","encrypt_type":1}}},` +
		`{"type":4,"file_item":{"file_name":"月报.pdf","len":"2485760","media":{"encrypt_query_param":"EP-PDF","aes_key":"QUJD","encrypt_type":1}}},` +
		`{"type":4,"file_item":{"file_name":"坏件.bin","len":"12","media":{}}}]}]}`)
	if _, err := svc.RefreshContextToken("accA1"); err != nil {
		t.Fatalf("假网关拉取一轮失败：%v", err)
	}
	if err := svc.SendText("accA1", "", "收到，正在排查。"); err != nil {
		t.Fatalf("假网关发送失败：%v", err)
	}
	// A1 开监听（A2 留未监听态）。
	if err := svc.StartAccountListener("accA1"); err != nil {
		t.Fatal(err)
	}

	f := openIMPage(t, w, h, svc)
	menuN := 2
	if w < 900 {
		menuN = 1 // 窄档 ⋯ 在聊天头部（当前账号），账号卡缺席
	}
	f.see("告警通知号")
	f.see("家用助手")
	f.see("待激活")
	f.see("坏件.bin") // 贴底视角：消息流尾部在场（Follow 咬底）
	f.see("收到，正在排查")
	f.see("目标：wxid_target1")
	f.shot("workbench")
	// 上翻不强拉回：脱底旧气泡可见；窄档视口短，逐格下滚验文字/图片/文件三形态。
	f.wheel(-4000)
	f.see("3 号机 CPU 过热")
	f.shot("stream-up")
	f.seeScrolled("微信图片_", 80)
	f.seeScrolled("月报.pdf", 80)
	f.wheel(6000)

	// 目标用户内联编辑（编辑态上屏看「存」钮：TextField 值非空时标签不上字）。
	f.click("✎")
	f.see("存")
	f.shot("target-edit")
	f.click("取消")

	// ⋯ 菜单 → 就地重命名（宽档第二张卡是家用助手；窄档只有头部一枚 ⋯）。
	f.clickN("⋯", menuN)
	f.click("重命名")
	f.see("存")
	f.shot("rename")
	f.click("取消")

	// ⋯ 菜单 → 删除确认闸（连带说明上屏，只到闸为止）。
	f.clickN("⋯", menuN)
	f.click("删除账号")
	f.see("解绑后：该账号监听将停止、本机凭据即刻失效")
	f.shot("del-confirm")
	f.click("取消")
	f.see("家用助手") // 闸前落刀必须为零

	// 附件草稿：真文件框（headless 排队回执）→ 草稿条 → 失败气泡 → 重试成功。
	path := filepath.Join(t.TempDir(), "巡检记录.txt")
	if err := os.WriteFile(path, []byte(strings.Repeat("巡检", 400)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.d.QueueOpenFiles([]string{path}, nil); err != nil {
		t.Fatal(err)
	}
	f.click("📎 附件")
	f.see("巡检记录.txt")
	f.see("文件 · 2.3 KiB") // SizeText 单源口径顺检（2400 字节）
	f.shot("draft")

	gate.setSendFails(true)
	f.click("发送")
	// 失败直出三证：回执行（单行截断）、失败气泡操作行（重试/丢弃只在失败气泡里）、
	// 草稿回退保留。「⚠️ 失败」首行在 440 高视口可能被气泡自身高度裁掉，不强断言。
	f.see("发送失败")
	f.see("重试")
	f.see("巡检记录.txt") // 草稿回退保留，可重试
	f.shot("send-fail")

	gate.setSendFails(false)
	f.click("重试")
	f.see("发送中…")
	f.shot("sending")
	f.see("巡检记录.txt") // 服务条目接管（发出·文件），草稿条已撤
	f.shot("sent")

	// 滚动贴底校验：消息流能滚（内层滚动区）。
	if err := f.d.Scroll(gfx.ScrollEvent{X: float32(w) * 0.6, Y: float32(h) * 0.5, DeltaY: -4000, Precise: true}); err != nil {
		t.Fatal(err)
	}
	f.pump()
}

// TestWechatIMHelpers 钉住页面翻话纯函数：倒计时变色线、时刻截断、图片分流、状态词徽标。
func TestWechatIMHelpers(t *testing.T) {
	if got, warn := wxQRCountdown(95); got != "1:35" || warn {
		t.Errorf("wxQRCountdown(95)=(%q,%v)，期望 1:35/false", got, warn)
	}
	if got, warn := wxQRCountdown(30); got != "0:30" || !warn {
		t.Errorf("wxQRCountdown(30)=(%q,%v)，期望 0:30/true（≤30s 变橙）", got, warn)
	}
	if got, _ := wxQRCountdown(-5); got != "0:00" {
		t.Errorf("wxQRCountdown(-5)=%q，期望钳到 0:00", got)
	}
	if got := wxClock("2026-12-13 10:25:07"); got != "10:25" {
		t.Errorf("wxClock=%q，期望 10:25", got)
	}
	if got := wxClock("昨天 10:25"); got != "昨天 10:25" {
		t.Errorf("wxClock 串形不符应原样透出，得 %q", got)
	}
	for name, want := range map[string]bool{
		"a.PNG": true, "b.jpeg": true, "c.webp": true, "月报.pdf": false, "无后缀": false,
	} {
		if got := wechatIsImageName(name); got != want {
			t.Errorf("wechatIsImageName(%q)=%v 期望 %v", name, got, want)
		}
	}
	if label, _, dim := wxQRPhase(wx.QRStatusConfirmed); label != "绑定成功" || !dim {
		t.Errorf("confirmed 应翻成「绑定成功」+罩灰，得 %q/%v", label, dim)
	}
	if label, _, _ := wxQRPhase("brand_new_word"); label != "等待扫码" {
		t.Errorf("词表外应兜底「等待扫码」不猜义，得 %q", label)
	}
}
