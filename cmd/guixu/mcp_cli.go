package main

import (
	"fmt"

	"guixu/internal/mcp"
)

// runMCP 是 `guixu mcp` 子命令：无头 stdio MCP server，七工具面
// （本机只读查询四件 + 出网探测两件 + 默认全关的端口查杀二段式一对）。
// stdout 是 JSON-RPC 协议通道，日志走 stderr；
// 不进单实例锁、不写任何数据文件（装配纪律见 internal/mcp 包注）。
//
// 接线（main.go run 的 switch 里）：case "mcp": return runMCP(args[1:])
func runMCP(args []string) error {
	var root string
	pos, err := parseArgs(args, map[string]*string{"--root": &root}, map[string]*bool{})
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return fmt.Errorf("mcp 不接受位置参数（跑 guixu 看用法）")
	}
	return mcp.Run(mcp.Options{OwnRoot: root, Version: Version})
}
