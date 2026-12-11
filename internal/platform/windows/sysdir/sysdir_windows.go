//go:build windows

// Package sysdir 是**系统目录定位**：归墟平台层的一个零件。
//
// 收口的动机：cmd 层大量"拼 powershell.exe / wsl.exe / explorer.exe 的
// 绝对路径"，每一处都直接 import x/sys/windows ⇒ syscall 散落。这里把
// 三个定位器包成纯 Go 签名，调用方只见 string。
package sysdir

import "golang.org/x/sys/windows"

// System 返回系统目录（%SystemRoot%\System32）。
func System() (string, error) {
	return windows.GetSystemDirectory()
}

// Windows 返回 Windows 根目录（%SystemRoot%）。
func Windows() (string, error) {
	return windows.GetWindowsDirectory()
}

// ProgramFiles 返回全体用户的 Program Files 目录。
func ProgramFiles() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
}
