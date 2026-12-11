package ipinfo

import (
	"strings"
	"testing"
)

func TestDiagnosticReport(t *testing.T) {
	for _, tc := range []struct {
		name, raw                      string
		trace, interrupted, incomplete bool
		want                           []string
	}{
		{"english ping", "Packets: Sent = 4, Received = 3, Lost = 1 (25% loss),\r\nMinimum = 1ms, Maximum = 7ms, Average = 4ms", false, false, false, []string{"已发送：4，已接收：3，丢失：1（25%）", "最短 1 ms，最长 7 ms，平均 4 ms"}},
		{"chinese ping", "数据包: 已发送 = 4，已接收 = 4，丢失 = 0 (0% 丢失)，\r\n最短 = 0ms，最长 = 1ms，平均 = 0ms", false, false, false, []string{"丢失：0（0%）", "最短 0 ms，最长 1 ms，平均 0 ms"}},
		{"total loss", "Packets: Sent = 4, Received = 0, Lost = 4 (100% loss),", false, false, false, []string{"丢失：4（100%）", "往返时间：无回复"}},
		{"missing times", "Packets: Sent = 4, Received = 1, Lost = 3 (75% loss),", false, false, true, []string{"丢失：3（75%）"}},
		{"english trace", "  1    <1 ms  *   12 ms   ::1\r\n  2    *   *   *   Request timed out.\r\nTrace complete.", true, false, false, []string{"1 | <1 ms | * | 12 ms | ::1", "2 | * | * | * | Request timed out."}},
		{"chinese trace", "  1  *  *  *  请求超时。\r\n跟踪完成。", true, false, false, []string{"1 | * | * | * | 请求超时。"}},
		{"partial trace", "  1   1 ms  *  <1 ms  127.0.0.1\r\n  2   *", true, false, true, []string{"1 | 1 ms | * | <1 ms | 127.0.0.1"}},
		{"cancelled", "  1  1 ms  *  2 ms  ::1\nTrace complete.", true, true, true, []string{"1 | 1 ms | * | 2 ms | ::1"}},
		{"unknown output", "Unknown host.", false, false, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := DiagnosticReport(tc.raw, tc.trace, 4, tc.interrupted)
			summary, raw, ok := strings.Cut(report, "\n原始输出\n")
			if !ok || raw != tc.raw || strings.Contains(summary, "结果不完整") != tc.incomplete {
				t.Fatalf("unexpected report: %s", report)
			}
			for _, want := range tc.want {
				if !strings.Contains(summary, want) {
					t.Errorf("missing %q in %s", want, summary)
				}
			}
		})
	}
}
