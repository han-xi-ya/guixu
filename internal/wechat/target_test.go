package wechat

import (
	"path/filepath"
	"testing"
)

func TestSetTargetUserID(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "wechat.json"))
	svc := NewService(store, filepath.Join(t.TempDir(), "attach"))
	if err := store.Upsert(Account{ID: "a1", RemarkName: "号一", IlinkUserID: "u-own"}); err != nil {
		t.Fatal(err)
	}
	// 写入并持久化。
	if err := svc.SetTargetUserID("a1", " user-b "); err != nil {
		t.Fatal(err)
	}
	acc, ok := store.AccountByID("a1")
	if !ok || acc.TargetUserID != "user-b" {
		t.Fatalf("未落账或未按预期修剪：%+v", acc)
	}
	// 空串 = 清除（发送回落 ilinkUserId 由 resolveTarget 负责，这里只管写）。
	if err := svc.SetTargetUserID("a1", ""); err != nil {
		t.Fatal(err)
	}
	if acc, _ = store.AccountByID("a1"); acc.TargetUserID != "" {
		t.Fatalf("清除失败：%q", acc.TargetUserID)
	}
	// 不存在的账号必须拒，不许静默成功。
	if err := svc.SetTargetUserID("nope", "x"); err == nil {
		t.Fatal("幽灵账号写入必须报错")
	}
	if err := svc.SetTargetUserID("", "x"); err == nil {
		t.Fatal("空 ID 必须报错")
	}
}
