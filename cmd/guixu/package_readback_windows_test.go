package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestPackageReadbackAfterFailedCommand(t *testing.T) {
	commandErr := errors.New("deployment rejected")
	queryErr := errors.New("registry unavailable")
	for _, tc := range []struct {
		name string
		snap packageSnapshot
		err  error
		want string
	}{
		{"present", packageSnapshot{Family: "direct", Version: "2.3.0.20"}, nil, "2.3.0.20"},
		{"absent", packageSnapshot{}, nil, "未检测到目标包注册"},
		{"unknown", packageSnapshot{}, queryErr, "无法确认注册状态"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			calls := 0
			_, err := packageReadback(ctx, windowsPackages[1], commandErr, func(c context.Context, p windowsPackage) (packageSnapshot, error) {
				calls++
				if _, ok := c.Deadline(); !ok || c.Err() != nil {
					t.Fatal("readback must have a live deadline")
				}
				return tc.snap, tc.err
			})
			if calls != 1 || !errors.Is(err, commandErr) || !strings.Contains(err.Error(), tc.want) || (tc.err != nil && !errors.Is(err, queryErr)) {
				t.Fatal(calls, err)
			}
		})
	}
}
