//go:build windows

// Package procenv 收口"当前进程环境块"的读取（syscall 收口纪律：
// x/sys/windows 只许出现在 internal/platform/windows 之下）。
package procenv

import "golang.org/x/sys/windows"

// Current 返回当前进程的环境串（KEY=VALUE 形态，来自进程令牌的环境块，
// 与子进程实际继承的一致，不受本进程后续 Setenv 影响）。
func Current() ([]string, error) {
	return windows.GetCurrentProcessToken().Environ(false)
}
