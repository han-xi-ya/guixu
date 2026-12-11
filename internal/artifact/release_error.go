package artifact

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var errProxyConfig = errors.New("代理配置无效")

func releaseConnectionError(err error) error {
	var op *net.OpError
	if errors.Is(err, errProxyConfig) || (errors.As(err, &op) && op.Op == "proxyconnect") {
		return fmt.Errorf("代理连接失败，请检查系统或环境变量中的代理设置后刷新：%w", err)
	}
	return fmt.Errorf("上游发布源连不上，请检查网络后刷新：%w", err)
}

// releaseStatusError 把上游状态码翻成可行动的话。
// wantToken：这是官方 API 路径**且没有 token**时的限流 —— 值得顺带告诉机主
// 配 GITHUB_TOKEN 能把配额从 60 提到 5000（后端算好话术，界面只翻话）。
func releaseStatusError(resp *http.Response, body string, wantToken bool) error {
	switch {
	case resp.StatusCode == http.StatusProxyAuthRequired:
		return fmt.Errorf("代理要求认证（HTTP 407），请检查代理设置后刷新")
	case resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode == http.StatusForbidden &&
		(resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "" || strings.Contains(strings.ToLower(body), "rate limit"))):
		recovery := rateLimitRecoveryHint(resp)
		msg := fmt.Sprintf("发布源限流（HTTP %d）", resp.StatusCode)
		if recovery != "" {
			msg += "，" + recovery + "，请稍后刷新"
		} else {
			msg += "，请等待限流解除后刷新"
		}
		if wantToken {
			msg += "；当前走匿名配额（60 次/小时），设置环境变量 GITHUB_TOKEN 可提升到 5000 次/小时"
		}
		return errors.New(msg)
	default:
		return fmt.Errorf("发布源返回 HTTP %d，请核对官方发布页后刷新", resp.StatusCode)
	}
}

// rateLimitRecoveryHint 从 Retry-After / X-RateLimit-Reset 头算出"大约多久后恢复"；
// 头缺失或值不合理（过去时刻、非数字）⇒ 空串，退回原来的"请等待"。
func rateLimitRecoveryHint(resp *http.Response) string {
	var d time.Duration
	if v := strings.TrimSpace(resp.Header.Get("Retry-After")); v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
			d = time.Duration(secs) * time.Second
		}
	}
	if d <= 0 {
		if v := strings.TrimSpace(resp.Header.Get("X-RateLimit-Reset")); v != "" {
			if unix, err := strconv.ParseInt(v, 10, 64); err == nil {
				if until := time.Until(time.Unix(unix, 0)); until > 0 {
					d = until
				}
			}
		}
	}
	if d <= 0 {
		return ""
	}
	if d < time.Minute {
		return fmt.Sprintf("约 %d 秒后可恢复", int64(d.Seconds())+1)
	}
	return fmt.Sprintf("约 %d 分钟后可恢复", int64((d+time.Minute-1)/time.Minute))
}
