package main

import (
	"errors"
	"strings"
	"testing"

	"guixu/internal/engine"
)

func TestWorkbenchUpdateMessage(t *testing.T) {
	for _, tc := range []struct {
		name, active string
		result       engine.UpdateResult
		err          error
		want, reject string
		kind         string
	}{
		{"request error", "1", engine.UpdateResult{}, errors.New("连接中断"), "检查失败：连接中断", "最新", "fail"},
		{"failed", "1", engine.NewUpdateFailed("超时"), nil, "检查失败 · 超时", "最新", "fail"},
		{"unsupported", "", engine.NewUnsupported("未登记"), nil, "不支持更新检查 · 未登记", "失败", "other"},
		{"cached", "1", engine.UpdateResult{Kind: engine.UpdateNone, Reason: "旧缓存"}, nil, "未发现更高版本 · 旧缓存", "已是最新", "none"},
		{"current", "1", engine.NewNoUpdate(), nil, "已是最新", "可更新", "none"},
		{"available", "1", engine.UpdateResult{Kind: engine.UpdateAvailable, Version: "2"}, nil, "可更新：1 → 2", "已是最新", "available"},
		{"no active version", " ", engine.UpdateResult{Kind: engine.UpdateAvailable, Version: "2"}, nil, "无生效版本，无法比较；上游版本 2", "可更新", "available"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, kind := workbenchUpdateMessage(tc.active, tc.result, tc.err)
			if !strings.Contains(got, tc.want) || strings.Contains(got, tc.reject) {
				t.Errorf("结果 %q 应包含 %q，不应包含 %q", got, tc.want, tc.reject)
			}
			if kind != tc.kind {
				t.Errorf("汇总档不对：%q ≠ %q", kind, tc.kind)
			}
		})
	}
}
