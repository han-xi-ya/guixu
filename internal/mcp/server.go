package mcp

import (
	"encoding/json"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	winport "guixu/internal/platform/windows"
	machineinfo "guixu/internal/platform/windows/sysinfo"
)

// 工具英文名（同 hanxi 契约：英文名 + 中文 description）。
// 注册顺序 = 风险次序声明：纯本机只读在前、出网探测居中、破坏性族压轴
// （线上 tools/list 由 mcp-go 按名字典排序，注册序仍是代码里的阅读次序与
// 审查锚点）；任何新增工具先过包规 1 的"会进云端模型上下文"审。
const (
	toolHostedStatus    = "guixu_hosted_status"
	toolEnvcheck        = "guixu_envcheck"
	toolSysinfo         = "guixu_sysinfo"
	toolLogRead         = "guixu_log_read"
	toolLanScan         = "guixu_lan_scan"
	toolPortscan        = "guixu_portscan"
	toolPortkillPrepare = "guixu_portkill_prepare"
	toolPortkillExecute = "guixu_portkill_execute"
)

// Deps 是 MCP server 的全部外联依赖（构造注入，单测以假件驱动全链路）。
type Deps struct {
	// OwnRoot 是归墟数据根（空 = dataroot 默认）。
	OwnRoot string
	// Version 进 serverInfo；空按 "dev"。
	Version string
	// Neighbors 为 nil 时接真 Windows 邻接通道；单测注入假邻居表。
	Neighbors lanBackend
	// Env 为 nil 时接 detect 包自注册表；单测注入假探测器。
	Env envDetector
	// Machine 为 nil 时接 sysinfo 真快照；单测注入假档案。
	Machine func() machineinfo.Report
	// PortProbe 为 nil 时接 winport.Scan 真拨号；单测注入假汇总。
	PortProbe portScanFunc
	// Release 为 nil 时接 porttable+procguard+procexec 真装配；单测注入假件。
	Release portRelease
	// Tokens 为 nil 时按生产 TTL 现建（token 只活在内存里，进程亡即散）。
	Tokens *killTokens
}

// NewMCPServer 组七工具面（八枚名字，portkill 为二段式一对）并返回可服务的实例。
func NewMCPServer(deps Deps) *server.MCPServer {
	version := deps.Version
	if version == "" {
		version = "dev"
	}
	nb := deps.Neighbors
	if nb == nil {
		nb = windowsLAN{}
	}
	env := deps.Env
	if env == nil {
		env = packageEnv{}
	}
	machine := deps.Machine
	if machine == nil {
		machine = machineinfo.Snapshot
	}
	probe := deps.PortProbe
	if probe == nil {
		probe = winport.Scan
	}
	rel := deps.Release
	if rel == nil {
		rel = windowsRelease{}
	}
	tokens := deps.Tokens
	if tokens == nil {
		tokens = newKillTokens(portkillTokenTTL, nil)
	}
	srv := server.NewMCPServer("guixu", version,
		server.WithToolCapabilities(false),
		server.WithRecovery(),
	)
	srv.AddTool(hostedStatusTool(), hostedStatusHandler(deps.OwnRoot))
	srv.AddTool(envcheckTool(), envcheckHandler(env))
	srv.AddTool(sysinfoTool(), sysinfoHandler(machine))
	srv.AddTool(logReadTool(), logsHandler(deps.OwnRoot))
	srv.AddTool(lanScanTool(), lanScanHandler(nb))
	srv.AddTool(portscanTool(), portscanHandler(probe))
	srv.AddTool(portkillPrepareTool(), portkillPrepareHandler(deps.OwnRoot, rel, tokens))
	srv.AddTool(portkillExecuteTool(), portkillExecuteHandler(deps.OwnRoot, rel, tokens))
	return srv
}

// resultPayload 统一外层结构：工具结果一律为单条紧凑 JSON 文本（省 token）。
type resultPayload map[string]any

// maxPayloadBytes 单工具文本载荷上限（同 hanxi 尺寸预算）：超限不硬截 JSON 字节
// （切进转义序列或对象结构会产出无效 JSON），而是回固定错误信封——
// 两工具的输出面都有界（账本条数 / 254 地址），触发它即是后端异常。
const maxPayloadBytes = 1 << 20

// textResult 序列化一个对象载荷为工具文本结果。
func textResult(payload any) (*mcp.CallToolResult, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return mcp.NewToolResultError("结果序列化失败，未能出数（不是没有结果）"), nil
	}
	if len(data) > maxPayloadBytes {
		return mcp.NewToolResultError("结果超过 1MB 载荷预算，拒绝下发（请收窄查询参数）"), nil
	}
	return mcp.NewToolResultText(string(data)), nil
}

// resultText 取出工具结果里的文本内容（测试与调用方复用）。
func resultText(res *mcp.CallToolResult) (string, error) {
	if res == nil {
		return "", fmt.Errorf("空结果")
	}
	if res.IsError {
		return "", fmt.Errorf("%s", firstText(res))
	}
	return firstText(res), nil
}

func firstText(res *mcp.CallToolResult) string {
	for _, c := range res.Content {
		if t, ok := c.(mcp.TextContent); ok {
			return t.Text
		}
	}
	return ""
}
