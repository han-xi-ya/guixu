//go:build windows

package sysinfo

import "golang.org/x/sys/windows"

// BuildNumber 是 RtlGetVersion 给出的真实构建号（不经注册表口径）。
func BuildNumber() uint32 {
	return windows.RtlGetVersion().BuildNumber
}
