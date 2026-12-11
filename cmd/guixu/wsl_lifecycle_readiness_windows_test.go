package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLifecycleReadinessProgressAndIsolation(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	fast := make(chan struct{}, 2)
	rows := lifecycleChecks{
		{label: "慢项", read: func(ctx context.Context) (string, error) {
			select {
			case <-release:
				return "结束", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}},
		{label: "拒绝访问", read: func(context.Context) (string, error) { return "", errors.New("访问被拒绝") }},
		{label: "版本", read: func(context.Context) (string, error) { return "2.4", nil }},
	}
	rows.start(func() { fast <- struct{}{} })
	for range 2 {
		select {
		case <-fast:
		case <-time.After(3 * time.Second):
			t.Fatal("慢项阻塞了其余检查")
		}
	}
	if !rows.poll() || rows[0].job.done == nil || !strings.Contains(rows[1].job.status, "访问被拒绝") || rows[2].job.value != "2.4" {
		t.Fatalf("慢项未完成时未呈现独立结果：%+v", rows)
	}
}

func TestLifecycleReadinessNoImplicitLaunch(t *testing.T) {
	var calls []string
	rows := lifecycleReadiness(func(_ context.Context, exe string, args ...string) (string, error) {
		if exe == "wsl.exe" {
			calls = append(calls, strings.Join(args, " "))
		}
		return "fixture", nil
	}, func(context.Context) (string, error) { return "fixture", nil })
	if rows.poll() || len(calls) != 0 {
		t.Fatal("查看页面时启动了检查")
	}
	for _, row := range rows {
		// Native build and registry probes are not needed for this command fixture.
		if row.label != "Windows 构建" && row.label != "待重启标记" {
			if _, err := row.read(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
	}
	slices.Sort(calls)
	if !slices.Equal(calls, []string{"--list --verbose", "--status", "--version"}) {
		t.Fatalf("unexpected WSL commands: %q", calls)
	}
}
