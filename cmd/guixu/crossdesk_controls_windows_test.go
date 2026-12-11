package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func TestCrossdeskLoginRemovalPreservesOtherValues(t *testing.T) {
	path := fmt.Sprintf(`Software\GuixuTest-Crossdesk-%d`, time.Now().UnixNano())
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer registry.DeleteKey(registry.CURRENT_USER, path)
	defer k.Close()
	if err := k.SetStringValue("guixu", "independent"); err != nil {
		t.Fatal(err)
	}
	if err := crossdeskRunSet(path, true); err != nil {
		t.Fatal(err)
	}
	cmd, exists, err := crossdeskRunRead(path)
	if err != nil || !exists || !strings.HasPrefix(cmd, `"`) || !strings.HasSuffix(cmd, `" start crossdesk`) {
		t.Fatalf("登录命令 %q，存在 %t：%v", cmd, exists, err)
	}
	if err := crossdeskRunSet(path, false); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := crossdeskRunRead(path); err != nil || exists {
		t.Fatalf("仍有登录项或回读失败：%v", err)
	}
	if v, _, err := k.GetStringValue("guixu"); err != nil || v != "independent" {
		t.Fatalf("归墟自己的登录项已改变：%q %v", v, err)
	}
}

func TestCrossdeskWatchCrashThenNormalExit(t *testing.T) {
	var versions []string
	launch := func(_ context.Context, pinned string) (string, <-chan error, error) {
		versions = append(versions, pinned)
		exited := make(chan error, 1)
		if len(versions) == 1 {
			exited <- errors.New("crash")
		} else {
			exited <- nil
		}
		return "1.2.3", exited, nil
	}
	got := crossdeskWatch(context.Background(), launch, 0, func(string) {})
	if len(versions) != 2 || versions[0] != "" || versions[1] != "1.2.3" || !strings.Contains(got, "正常退出") {
		t.Fatalf("launch versions %v; result %q", versions, got)
	}
}

func TestCrossdeskCancelBackoffPreventsRestart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	starts := 0
	launch := func(context.Context, string) (string, <-chan error, error) {
		starts++
		ch := make(chan error, 1)
		ch <- errors.New("crash")
		return "1", ch, nil
	}
	crossdeskWatch(ctx, launch, time.Hour, func(s string) {
		if strings.Contains(s, "重试") {
			cancel()
		}
	})
	if starts != 1 {
		t.Fatalf("取消后重新启动了 CrossDesk：%d", starts)
	}
}
