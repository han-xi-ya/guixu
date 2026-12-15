// mcp_repoint.go 把"客户端 MCP 登记跟生效版本"接到版本动作之后：
// 装/卸/切版/升级让 <root>/versions/<id>/<旧版>/… 失效时，各客户端
// mcpServers 里指向它的 command/args 自动改指生效版目录——与桌面 .lnk
// 跟链（refreshHostedLink）同一时机、同一纪律。没认定生效版就不动
// （生效是决定，不是副作用）。
package main

import (
	"fmt"
	"strings"

	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/ledger"
	"guixu/internal/mcpwizard"
)

// repointHostedMCP 在 id 的版本树变化后调用（默认数据根）；返回改指话术（空 = 没动）。
func repointHostedMCP(id string) string { return repointHostedMCPAt(dataroot.Root(), id) }

// repointHostedMCPAt 是指定数据根的实体：CLI --root 与界面默认根共用。
// 台账/生效版读不到、没有生效版都静默跳过——登记留着旧路径，下次动作再跟。
func repointHostedMCPAt(root, id string) string {
	book, err := ledger.ReadOwnLedger(root)
	if err != nil {
		return ""
	}
	e := book.Entries[id]
	if e == nil || e.ActiveVersion == "" {
		return ""
	}
	out := mcpwizard.RepointVersions(
		dataroot.SoftwareDirIn(root, id),
		dataroot.VersionDirIn(root, id, e.ActiveVersion))
	if len(out) == 0 {
		return ""
	}
	parts := make([]string, 0, len(out))
	for _, r := range out {
		parts = append(parts, fmt.Sprintf("%s·%s→%s", r.Client, r.Server, e.ActiveVersion))
	}
	return "MCP 登记已跟到生效版 " + e.ActiveVersion + "（" + strings.Join(parts, "，") + "）"
}

// repointUpgradedMCP 是一键升级批量的接法：只跟真装成且切了生效版的家。
func repointUpgradedMCP(root string, items []engine.UpgradeItem) []string {
	var notes []string
	for _, it := range items {
		if it.State != engine.UpgradeInstalled || it.To == "" {
			continue
		}
		if n := repointHostedMCPAt(root, it.ID); n != "" {
			notes = append(notes, it.ID+"："+n)
		}
	}
	return notes
}
