package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestPackageJobPreservesLateReadback(t *testing.T) {
	for _, failed := range []bool{false, true} {
		var job ipJob[string]
		woke := make(chan struct{})
		job.startWithResult(func() { close(woke) }, 0, func(ctx context.Context) (string, error) {
			<-ctx.Done()
			var commandErr error
			if failed {
				commandErr = ctx.Err()
			}
			s, err := packageReadback(ctx, windowsPackages[0], commandErr, func(check context.Context, p windowsPackage) (packageSnapshot, error) {
				return packageSnapshot{Family: p.family, Version: "7.0.0.0"}, check.Err()
			})
			if err != nil {
				return "", err
			}
			return nanaVerifyResult(windowsPackages[0], s, "7.0.0.0")
		})
		select {
		case <-woke:
		case <-time.After(time.Second):
			t.Fatal("未收到结果")
		}
		job.poll()
		if failed {
			if !strings.HasPrefix(job.status, "失败：") || !strings.Contains(job.status, "当前用户回读") || !strings.Contains(job.status, "7.0.0.0") {
				t.Fatal(job.status)
			}
		} else if job.status != "已完成" || !strings.Contains(job.value, "7.0.0.0") {
			t.Fatal(job.status, job.value)
		}
	}
}
