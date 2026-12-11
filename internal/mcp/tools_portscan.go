package mcp

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	winport "guixu/internal/platform/windows"
)

// 无头面的收口（比 GUI 页更紧：交互页有人盯着进度条，模型通道只许小口探）。
const (
	// portProbeMaxPorts 单次调用的端口数上限：超限拒扫并说明——端口集是调用方
	// 点名的，静默砍半等于把"没探"演成"探过没开"，不许。
	portProbeMaxPorts = 200
	// portProbeMaxTimeout 是单端口超时的钳位——真出网动作在无头通道不许长挂。
	portProbeMaxTimeout = 3 * time.Second
	// portProbeDefaultTimeout 沿用包内默认（600ms）。
	portProbeDefaultTimeout = winport.PortScanDefaultTimeout
)

// portScanFunc 与 winport.Scan 同签名（生产直接挂真函数；单测注入假拨号结果，
// 不发一个真包）。onPort 语义照包约定：多 worker 并发回调，实现方自带锁。
type portScanFunc func(ctx context.Context, target string, ports []int,
	o winport.ScanOptions, onPort func(winport.PortResult)) (winport.Summary, error)

// portscanHandler 组 guixu_portscan 的处理器：解析端口表达式 → 有界一轮并发 →
// 逐口结果 + 汇总。ctx 由 stdio server 传入，客户端断开即收手。
func portscanHandler(scan portScanFunc) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		target, err := req.RequireString("target")
		if err != nil {
			return mcp.NewToolResultError("缺少 target 参数（单个 IP 或主机名）"), nil
		}
		ports, err := winport.ParsePorts(req.GetString("ports", ""))
		if err != nil {
			return mcp.NewToolResultErrorf("端口表达式非法：%v（支持散点与区间，如 22,80,8000-8010）", err), nil
		}
		if len(ports) > portProbeMaxPorts {
			return mcp.NewToolResultErrorf("端口集共 %d 个，超过单次上限 %d：请收窄表达式或分批调用，本工具不静默裁剪", len(ports), portProbeMaxPorts), nil
		}
		timeout := time.Duration(req.GetInt("timeoutSeconds", 0)) * time.Second
		if timeout <= 0 {
			timeout = portProbeDefaultTimeout
		}
		clamped := false
		if timeout > portProbeMaxTimeout {
			timeout, clamped = portProbeMaxTimeout, true
		}

		// 逐口结果经 onPort 现场收集（Summary 只汇总 open 集，全量事实自己记账）。
		var mu sync.Mutex
		var results []resultPayload
		summary, serr := scan(ctx, target, ports, winport.ScanOptions{Timeout: timeout},
			func(r winport.PortResult) {
				row := resultPayload{"port": r.Port, "status": string(r.Status)}
				if r.Service != "" {
					row["service"] = r.Service
				}
				if r.Latency > 0 {
					row["latencyMs"] = r.Latency.Milliseconds()
				}
				if r.Note != "" {
					row["note"] = r.Note
				}
				mu.Lock()
				results = append(results, row)
				mu.Unlock()
			})
		sort.Slice(results, func(i, j int) bool {
			return results[i]["port"].(int) < results[j]["port"].(int)
		})
		payload := resultPayload{
			"target":      summary.Target,
			"requested":   len(ports),
			"scanned":     summary.Scanned,
			"openCount":   len(summary.Open),
			"elapsedMs":   summary.Elapsed.Milliseconds(),
			"timeoutMs":   timeout.Milliseconds(),
			"results":     results,
			"concurrency": winport.PortScanDefaultConcurrency,
			"note":        "timeout 与 failed 是「没确认」，不等于「关着」（判定四档如实分账）",
		}
		if clamped {
			payload["note"] = joinNotes(payload["note"], "单端口超时已钳到上限 3 秒")
		}
		if summary.Scanned < len(ports) {
			payload["truncated"] = true
			payload["note"] = joinNotes(payload["note"], "未探完全部端口（到点收手），已探部分是真账")
		}
		if serr != nil {
			return mcp.NewToolResultErrorf("端口探测中断：%v（已探部分不作数，请收窄范围重试）", serr), nil
		}
		return textResult(payload)
	}
}

// portscanTool 声明端口探测工具：出网动作如实写进 description（包规 1）。
func portscanTool() mcp.Tool {
	return mcp.NewTool(toolPortscan,
		mcp.WithDescription("对单个目标的多个 TCP 端口做一轮有界的 connect 探测（主动出网动作："+
			"每个端口发起一次连接、连上即关，不读取也不写入目标任何内容）。"+
			"参数：target（单个 IP 或主机名）、ports（散点+区间表达式，如 22,80,8000-8010）、"+
			"可选 timeoutSeconds（单端口超时秒数，钳到最大 3）。"+
			"上限：单次 ≤200 端口（超限报错不裁剪），并发沿用包内默认。"+
			"结果四档如实分账：open（连上）、closed（明确拒绝）、timeout（无响应，不等于关）、failed（其它错误带原文）。"),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(true),
		mcp.WithString("target", mcp.Required(), mcp.Description("要探测的目标（单个 IP 或主机名）")),
		mcp.WithString("ports", mcp.Required(), mcp.Description("端口表达式：散点与区间逗号分隔，如 22,80,8000-8010（单次 ≤200 口）")),
		mcp.WithNumber("timeoutSeconds", mcp.Description("单端口连接超时秒数（默认 0.6，最大 3，超出钳到 3）")),
	)
}
