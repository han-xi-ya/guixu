//go:build windows

// Package windows 收纳直接落到本机系统能力的平台件。
//
// 本文件解决"一体 exe"的最后一公里：发布版按 `-H=windowsgui` 链接
// （双击不开黑窗），代价是从终端起它时进程没有控制台句柄，
// stdout/stderr 写出去无人收。子命令入口调一次 AttachParentConsole，
// `guixu.exe <子命令>` 在 cmd/PowerShell 里照常出字。
package windows

import (
	"os"

	xw "golang.org/x/sys/windows"
)

// attachParentProcess 是 AttachConsole 的保留参数：挂到"起我的那个控制台"。
const attachParentProcess = uint32(0xFFFFFFFF)

// kernel32 入口：x/sys 未导出 GetConsoleWindow/AttachConsole，按平台层惯例
// 走 LazySystemDLL（syscall 只许出现在 internal/platform/windows，判据卡着）。
var (
	kernel32          = xw.NewLazySystemDLL("kernel32.dll")
	procGetConsoleWin = kernel32.NewProc("GetConsoleWindow")
	procAttachConsole = kernel32.NewProc("AttachConsole")
)

// AttachParentConsole 把父进程的控制台接到本进程，并重开 stdout/stderr。
//
// 只在**标准输出句柄为空**时动手——那是"GUI 子系统从 cmd/PowerShell 起、
// 没人给它句柄"的场景；若句柄已在（管道、重定向、控制台版、Git-Bash），
// 原样别碰，碰了反而把能用的出口顶掉。任何一步不成都**静默继续**：
// 这是锦上添花的接线，丢输出远好过把子命令弄崩。
func AttachParentConsole() {
	if h, err := xw.GetStdHandle(xw.STD_OUTPUT_HANDLE); err == nil && h != 0 && h != xw.InvalidHandle {
		return
	}
	if hwnd, _, _ := procGetConsoleWin.Call(); hwnd != 0 {
		return // 本来就有控制台
	}
	if ret, _, _ := procAttachConsole.Call(uintptr(attachParentProcess)); ret == 0 {
		return
	}
	if f := openConout(); f != nil {
		os.Stdout = f
	}
	if f := openConout(); f != nil {
		os.Stderr = f
	}
}

// openConout 打开当前控制台的屏幕缓冲（CONOUT$）为可写文件。
func openConout() *os.File {
	h, err := xw.CreateFile(
		xw.StringToUTF16Ptr("CONOUT$"),
		xw.GENERIC_READ|xw.GENERIC_WRITE,
		xw.FILE_SHARE_READ|xw.FILE_SHARE_WRITE,
		nil, xw.OPEN_EXISTING, 0, 0,
	)
	if err != nil || h == xw.InvalidHandle {
		return nil
	}
	return os.NewFile(uintptr(h), "conout$")
}
