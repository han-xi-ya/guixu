package ipinfo

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	packetStats = regexp.MustCompile(`(?i)(?:Sent|已发送)\s*=\s*(\d+)\s*[,，]\s*(?:Received|已接收)\s*=\s*(\d+)\s*[,，]\s*(?:Lost|丢失)\s*=\s*(\d+)\s*[(（]\s*(\d+)\s*[%％]`)
	timeStats   = regexp.MustCompile(`(?i)(?:Minimum|最短)\s*=\s*(\d+)\s*ms\s*[,，]\s*(?:Maximum|最长)\s*=\s*(\d+)\s*ms\s*[,，]\s*(?:Average|平均)\s*=\s*(\d+)\s*ms`)
	hopNumber   = regexp.MustCompile(`^\d+(?:\s|$)`)
	hopRow      = regexp.MustCompile(`(?i)^(\d+)\s+(\*|<?\s*\d+\s*ms)\s+(\*|<?\s*\d+\s*ms)\s+(\*|<?\s*\d+\s*ms)\s+(.+)$`)
)

// DiagnosticReport summarizes one command's output without issuing further probes.
func DiagnosticReport(raw string, trace bool, count int, interrupted bool) string {
	var b strings.Builder
	complete := false
	if trace {
		b.WriteString("逐跳结果\n跳数 | 探测 1 | 探测 2 | 探测 3 | 节点 / 状态\n")
		rows, malformed, ended := 0, false, false
		for line := range strings.SplitSeq(raw, "\n") {
			line = strings.TrimSpace(line)
			if strings.EqualFold(line, "Trace complete.") || strings.TrimRight(line, "。.") == "跟踪完成" {
				ended = true
			}
			if !hopNumber.MatchString(line) {
				continue
			}
			m := hopRow.FindStringSubmatch(line)
			if m == nil {
				malformed = true
				continue
			}
			rows++
			if m[1] != strconv.Itoa(rows) {
				malformed = true
			}
			b.WriteString(strings.Join(m[1:], " | "))
			b.WriteByte('\n')
		}
		complete = rows > 0 && ended && !malformed
	} else {
		b.WriteString("Ping 摘要\n")
		p := packetStats.FindStringSubmatch(raw)
		if p != nil {
			fmt.Fprintf(&b, "已发送：%s，已接收：%s，丢失：%s（%s%%）\n", p[1], p[2], p[3], p[4])
			complete = p[1] == strconv.Itoa(count)
		}
		if t := timeStats.FindStringSubmatch(raw); t != nil {
			fmt.Fprintf(&b, "往返时间：最短 %s ms，最长 %s ms，平均 %s ms\n", t[1], t[2], t[3])
		} else if p != nil && p[2] == "0" {
			b.WriteString("往返时间：无回复\n")
		} else {
			complete = false
		}
	}
	if interrupted || !complete {
		b.WriteString("结果不完整，请参阅原始输出。\n")
	}
	b.WriteString("\n原始输出\n")
	b.WriteString(raw)
	return b.String()
}
