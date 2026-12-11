//go:build windows

package procexec

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// 自更新落位与交接重启要用的两枚裸零件。syscall 收口在本包（见包注释第 3 条）：
// internal/selfupdate 只管编排（先改名让位还是先顶、坏了怎么回滚），
// Win32 的形状在这里拍板。

// MoveOver 把 from 移到 to 并**顶掉已存在的目标**。
//
// Windows 语义（正是自更新能成立的前提）：正在执行的映像文件**不许写开，
// 但允许改名**——MoveFileExW 带着 REPLACE_EXISTING 既能做同目录改名，
// 也能把新件跨目录顶到原路径。失败返回系统错误原文，上层如实上报。
func MoveOver(from, to string) error {
	fromPtr, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	toPtr, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(fromPtr, toPtr, windows.MOVEFILE_REPLACE_EXISTING)
}

// StartDetached 把 exePath 作为**分离进程**拉起：不随调用方控制台的生死，
// 也不组进调用方的进程组（Ctrl+Close 之类不许连坐——与包注释里
// CREATE_NEW_PROCESS_GROUP 的同一条理由）。env 是完整的新进程环境表。
// 拉起即返回，收尸不管：本进程随即退出，孤儿由系统认领。
func StartDetached(exePath string, env []string) error {
	cmd := exec.Command(exePath)
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP,
	}
	return cmd.Start()
}
