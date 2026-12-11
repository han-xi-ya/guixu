//go:build windows

package unpack

import "strings"

// longPath 给绝对、已规范化的路径加 Windows 扩展长度前缀 `\\?\`，
// 解除 260 字符 MAX_PATH 限制。深层嵌套的便携包（QuickLook 插件、Electron
// node_modules 等）不加这个前缀会在 mkdir 时报"找不到路径"。
//
// 前提：p 必须是 filepath.Abs/Join 产出的绝对、无反斜杠以外分隔、无 `.`/`..`
// 的路径（safeJoin 已保证）。`\\?\` 关闭系统规范化，路径必须逐字正确。
func longPath(p string) string {
	if strings.HasPrefix(p, `\\?\`) {
		return p
	}
	if strings.HasPrefix(p, `\\`) {
		return `\\?\UNC\` + p[2:] // UNC：\\server\share → \\?\UNC\server\share
	}
	return `\\?\` + p
}
