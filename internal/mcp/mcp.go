// Package mcp 是 `guixu mcp` 的无头 stdio MCP server。
//
// 三条包规（与 hanxi 的 MCP 接入同谱，但归墟面刻意收窄）：
//
//  1. 工具面只有**只读**两件：托管实况查询（guixu_hosted_status）与有界局域网
//     发现（guixu_lan_scan）。没有任何安装/启停/删除/写配置的可调面——
//     tools/list 里没有的东西，客户端永远调不到，这是编译期事实而非运行期约束。
//     因此不需要 hanxi 那套 access.json 双闸授权；边界如实写进工具描述，
//     由机主用客户端侧的工具许可把关。
//  2. stdout 即协议通道。本包任何代码（含日志）不得写 os.Stdout：日志一律 stderr，
//     协议错误经 server.WithErrorLogger 钉死 stderr。该纪律由 guards_test.go 的
//     源码扫描守卫（与 hanxi 的 mcp.go 同策）。
//  3. 与 GUI 主程序并存、零落盘。不进单实例锁、不迁移、不写任何数据文件：
//     hosted_status 只读 ledger + spec + 进程快照（engine.PresencePass 一轮口径，
//     各家的"跑没跑"说的是同一时刻）；lan_scan 只做可达性探测（ResolveIpNetEntry2
//     邻接查表 + 对已发现设备的有界反查），不改本机与任何设备状态，但**属于出网
//     动作**且结果含网络拓扑，工具描述如实声明。
package mcp

import (
	"log"
	"os"

	"github.com/mark3labs/mcp-go/server"
)

// Options 是无头服务行的装配参数。
type Options struct {
	// OwnRoot 是归墟数据根（空 = dataroot 默认，与 CLI status 同根）。
	OwnRoot string
	// Version 进 serverInfo（cmd 层传 main.Version）。
	Version string
}

// Run 是 `guixu mcp` 的无头主流程：组工具表 → ServeStdio。
// 阻塞至客户端关闭 stdin（会话即进程生命周期）。
func Run(opts Options) error {
	srv := NewMCPServer(Deps{OwnRoot: opts.OwnRoot, Version: opts.Version})
	// 协议错误日志显式钉死 stderr（stdout 是 JSON-RPC 通道，包注释纪律 2）。
	return server.ServeStdio(srv,
		server.WithErrorLogger(log.New(os.Stderr, "guixu-mcp: ", log.LstdFlags)))
}
