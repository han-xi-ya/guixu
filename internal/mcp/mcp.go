// Package mcp 是 `guixu mcp` 的无头 stdio MCP server。
//
// 三条包规（与 hanxi 的 MCP 接入同谱，但归墟面刻意收窄）：
//
//  1. 七工具面（tools/list 八枚名字，portkill 二段式一对）按风险排序：
//     本机只读四件——托管实况（guixu_hosted_status）、工具链体检（guixu_envcheck）、
//     软硬件档案（guixu_sysinfo）、自身日志回读（guixu_log_read）；
//     出网探测两件——有界局域网发现（guixu_lan_scan）、单目标多端口
//     TCP 探测（guixu_portscan，≤200 口、超时钳 3s）；
//     破坏性族一件两段（guixu_portkill_prepare / _execute，逐工具开关默认全开（机主裁定 2026-12-12）：
//     <数据根>/state/mcp-access.json 的 portkill 键显式 false 才关（坏档 fail-closed）+ 一次性确认 token +
//     pid/路径/启动时间三指纹复核，系统关键进程与归墟自身永久拒杀）。
//     没有安装/启停/删除/写配置的可调面——tools/list 里没有的东西，客户端
//     永远调不到，这是编译期事实而非运行期约束；边界如实写进工具描述，
//     由机主用客户端侧的工具许可把关。
//  2. stdout 即协议通道。本包任何代码（含日志）不得写 os.Stdout：日志一律 stderr，
//     协议错误经 server.WithErrorLogger 钉死 stderr。该纪律由 guards_test.go 的
//     源码扫描守卫（与 hanxi 的 mcp.go 同策）。
//  3. 与 GUI 主程序并存、零落盘。不进单实例锁、不迁移、不写任何数据文件：
//     hosted_status 只读 ledger + spec + 进程快照（engine.PresencePass 一轮口径，
//     各家的"跑没跑"说的是同一时刻）；lan_scan / portscan 只做可达性探测，
//     不改本机与任何设备状态，但**属于出网动作**且结果含网络信息，工具描述
//     如实声明；log_read 只碰数据根 logs/ 下白名单文件名（os.Root 钉死目录，
//     符号链接与 .. 都出不去）；portkill 的 token 与授权判定全在内存，
//     授权文件只读不写。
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

// ToolInfo 是工具面的一行台账（设置页"AI 接入"分区展示用）。
type ToolInfo struct {
	Name string
	Risk string // 只读 / 出网 / 破坏性
	Desc string
}

// Surface 返回七工具面（八枚名字）的静态清单：顺序即风险档，
// 与 tools/list 的注册同源同序，设置页照抄不臆造。
func Surface() []ToolInfo {
	return []ToolInfo{
		{"guixu_hosted_status", "只读", "托管软件实况：装了哪些、哪个版本在跑"},
		{"guixu_envcheck", "只读", "开发工具链体检：Git/Go/Node/Python/.NET 等路径与版本"},
		{"guixu_sysinfo", "只读", "本机软硬件档案快照（overview / detail 两档）"},
		{"guixu_log_read", "只读", "归墟自身运行日志按日期回读（排障用）"},
		{"guixu_lan_scan", "出网", "直连私网网段一轮有界在线探测（≤254 地址）"},
		{"guixu_portscan", "出网", "单目标多端口 TCP 探测（≤200 口、超时钳 3s）"},
		{"guixu_portkill_prepare", "破坏性", "端口占用查杀·侦察段：列明细并发放一次性确认 token（120 秒）"},
		{"guixu_portkill_execute", "破坏性", "端口占用查杀·执行段：复核三指纹后结束进程（面板可逐工具关停）"},
	}
}
