package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestWcfgShutdownSafety(t *testing.T) {
	list := "--list --running --quiet"
	known := func() (map[string]string, error) {
		return map[string]string{"A": "a", "B": "b"}, nil
	}
	for _, tc := range []struct {
		name, current, after, want string
		failAt, calls              int
	}{
		{"unchanged reordered", "B\r\nA", "", "已无运行实例", 0, 3},
		{"changed", "B", "", "已变化", 0, 1},
		{"stopped externally", "", "", "未执行关闭", 0, 1},
		{"unrecognized output", "unexpected text", "", "不能确认", 0, 1},
		{"precheck failed", "", "", "无法列出", 1, 1},
		{"command failure still read back", "A\nB", "", "关闭命令失败", 2, 3},
		{"still running", "A\nB", "A", "仍在运行：A", 0, 3},
		{"readback failed", "A\nB", "", "状态未知", 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			run := func(_ context.Context, exe string, args ...string) (string, error) {
				if exe != "wsl.exe" {
					t.Fatalf("unexpected executable %s", exe)
				}
				calls = append(calls, strings.Join(args, " "))
				if len(calls) == tc.failAt {
					return "", errors.New("fixture failure")
				}
				if len(calls) == 1 {
					return tc.current, nil
				}
				return tc.after, nil
			}
			msg, err := wcfgShutdown(context.Background(), []string{"A", "B"}, run, known)
			if (err == nil) != (tc.name == "unchanged reordered") {
				t.Fatalf("message %q, error %v", msg, err)
			}
			if err != nil {
				msg = err.Error()
			}
			if !strings.Contains(msg, tc.want) || !slices.Equal(calls, []string{list, "--shutdown", list}[:tc.calls]) {
				t.Fatalf("calls %v, receipt %q", calls, msg)
			}
		})
	}
}
