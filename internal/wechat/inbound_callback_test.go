package wechat

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// 入站消息落进聊天流后必须同时催帧（OnUpdate）并回调 OnInbound（系统通知接线点）；
// 只靠 OnToken 会在追加消息前唤醒界面，且无 context_token 的消息不会触发 OnToken。
func TestInboundMessageNotifiesUIAndHook(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ilink/bot/getupdates" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ret":0,"get_updates_buf":"buf-1","msgs":[{"from_user_id":"wxid_u1","context_token":"ctx-1","item_list":[{"type":1,"text_item":{"text":"3 号机 CPU 过热"}}]}]}`)
	}))
	defer server.Close()

	store := NewStore(filepath.Join(t.TempDir(), "wechat.json"))
	if err := store.Upsert(Account{ID: "acc1", RemarkName: "告警通知号", BotToken: "tok-1"}); err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, t.TempDir())
	defer svc.StopAll()
	svc.defaultClient = NewClient(server.URL)

	var updates atomic.Int32
	svc.OnUpdate = func() { updates.Add(1) }
	var got []InboundMessage
	svc.OnInbound = func(m InboundMessage) { got = append(got, m) }

	token, err := svc.RefreshContextToken("acc1")
	if err != nil {
		t.Fatalf("拉取一轮失败：%v", err)
	}
	if token != "ctx-1" {
		t.Errorf("token=%q 期望 ctx-1", token)
	}
	if len(got) != 1 {
		t.Fatalf("OnInbound 被调 %d 次，期望 1 次", len(got))
	}
	if got[0].AccountID != "acc1" || got[0].Text != "3 号机 CPU 过热" {
		t.Errorf("OnInbound 载荷=%+v", got[0])
	}
	if updates.Load() < 2 {
		t.Errorf("OnUpdate 只被调 %d 次，入站消息追加后必须再催一次帧", updates.Load())
	}
	chat := svc.Chat("acc1")
	if len(chat) != 1 || chat[0].Text != "3 号机 CPU 过热" {
		t.Errorf("聊天流=%+v", chat)
	}
	if name := svc.RemarkName("acc1"); name != "告警通知号" {
		t.Errorf("RemarkName=%q 期望 告警通知号", name)
	}
}
