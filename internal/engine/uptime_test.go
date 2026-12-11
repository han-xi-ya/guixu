package engine

import (
	"testing"
	"time"
)

// UptimeText 是纯函数判据：档位边界、跨天、恰好整点、以及两条"不许编"的
// 输入（零值启动时刻、未来时刻）都必须留空。

func TestUptimeTextBands(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name  string
		since time.Time
		want  string
	}{
		// —— 不许编的两档 ——
		{"零值启动时刻留空", time.Time{}, ""},
		{"未来时刻留空（时钟往回跳过不硬算）", now.Add(time.Second), ""},
		// —— <1 分 ——
		{"刚起（正好等于 now）", now, "<1 分"},
		{"59 秒", now.Add(-59 * time.Second), "<1 分"},
		// —— N 分 ——
		{"恰好 1 分", now.Add(-time.Minute), "1 分"},
		{"59 分", now.Add(-59 * time.Minute), "59 分"},
		{"119 分是小时档不是 119 分", now.Add(-119 * time.Minute), "1 小时 59 分"},
		// —— N 小时 M 分 ——
		{"恰好整点省零头（1 小时）", now.Add(-time.Hour), "1 小时"},
		{"恰好整点省零头（4 小时）", now.Add(-4 * time.Hour), "4 小时"},
		{"4 小时 58 分", now.Add(-4*time.Hour - 58*time.Minute), "4 小时 58 分"},
		{"差一分钟到一天", now.Add(-23*time.Hour - 59*time.Minute), "23 小时 59 分"},
		// —— N 天 M 小时 ——
		{"恰好一天", now.Add(-24 * time.Hour), "1 天"},
		{"一天整点省零头", now.Add(-48 * time.Hour), "2 天"},
		{"1 天 1 小时", now.Add(-25 * time.Hour), "1 天 1 小时"},
		{"2 天 13 小时", now.Add(-61 * time.Hour), "2 天 13 小时"},
		{"30 天", now.Add(-30 * 24 * time.Hour), "30 天"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := UptimeText(tc.since, now); got != tc.want {
				t.Errorf("UptimeText(%v, now)=%q, 期望 %q", tc.since.Format(time.RFC3339), got, tc.want)
			}
		})
	}
}

// 单调性 sanity：档位字符串是给人扫一眼的，跨度大的不许落到小档。
func TestUptimeTextDoesNotBackslide(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	spans := []time.Duration{
		30 * time.Second,
		30 * time.Minute,
		13 * time.Hour,
		50 * time.Hour,
	}
	var last string
	for _, sp := range spans {
		got := UptimeText(now.Add(-sp), now)
		if got == "" {
			t.Fatalf("跨度 %v 给了空串", sp)
		}
		if got == last {
			t.Errorf("跨度 %v 与上一档撞了（%s），档位断了", sp, got)
		}
		last = got
	}
}
