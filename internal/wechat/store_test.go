package wechat

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "wechat.json")
	s := NewStore(path)
	if err := s.Load(); err != nil {
		t.Fatal(err)
	}
	if accs, err := s.Accounts(); err != nil || len(accs) != 0 {
		t.Fatalf("空账起步失败：%v %v", err, accs)
	}
	if err := s.Upsert(Account{ID: "bot-1", RemarkName: "通知号", BotToken: "tok"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Upsert(Account{ID: "bot-2", RemarkName: "测试号", BotToken: "tok2"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Upsert(Account{ID: "bot-1", RemarkName: "改名了", BotToken: "tok"}); err != nil {
		t.Fatal(err)
	}

	// 重开读回：两枚、改名生效。
	s2 := NewStore(path)
	accs, err := s2.Accounts()
	if err != nil {
		t.Fatal(err)
	}
	if len(accs) != 2 {
		t.Fatalf("账号数=%d 期望 2", len(accs))
	}
	for _, a := range accs {
		if a.ID == "bot-1" && a.RemarkName != "改名了" {
			t.Errorf("覆盖没生效：%+v", a)
		}
	}
	if _, ok := s2.AccountByID("bot-2"); !ok {
		t.Error("按 ID 取不到 bot-2")
	}

	// 凭据文件权限收紧（0600）——Windows 不落地 Unix 权限位，只在类 POSIX 上断言。
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(path); err == nil && fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("wechat.json 权限过宽：%v", fi.Mode())
		}
	}
}

func TestStoreCorruptIsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wechat.json")
	if err := os.WriteFile(path, []byte("{这不是 json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewStore(path)
	if err := s.Load(); err == nil {
		t.Fatal("坏账必须报错，不许演成空账")
	}
}

func TestStoreDeleteAndUniqueBelow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wechat.json")
	s := NewStore(path)
	_ = s.Upsert(Account{ID: "a"})
	_ = s.Upsert(Account{ID: "b"})
	if err := s.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if accs, _ := s.Accounts(); len(accs) != 1 || accs[0].ID != "b" {
		t.Fatalf("删除后账不对：%+v", accs)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "报告.pdf"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := uniqueBelow(dir, "报告.pdf")
	if filepath.Base(got) != "报告 (2).pdf" {
		t.Errorf("重名落点不对：%s", got)
	}
}
