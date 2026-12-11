//go:build !windows

package unpack

// longPath 在非 Windows 平台是恒等函数（POSIX 无 MAX_PATH 硬限，且 `\\?\` 前缀无意义）。
func longPath(p string) string { return p }
