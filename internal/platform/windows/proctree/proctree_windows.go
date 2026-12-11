//go:build windows

// Package proctree 是平台层的「进程树强杀」零件：对一份**身份可复核**的
// 进程，grace=0 结束它连同全部后代（含 Tauri/WebView2 这类子进程树）。
//
// 为什么需要这一层：归墟通用 Stop 只结束主 pid（procexec.StopVerified），
// 而实证（旧实现internal/modules/markeron service.go:424 与 JobObject
// KILL_ON_JOB_CLOSE 的形状）是 MarkerOn 这类程序没有优雅退出通道，
// 关窗只死主进程、WebView2 子树留在场上。JobObject 要出生时就在带 Job
// 的父进程下起——通用引擎已经以普通 CreateProcess 起的实例做不到，
// 于是按同一口径做「复核 → 快照 → 后代遍历 → 先叶后根 Terminate」。
//
// 纪律（红线 A4 同族）：
//   - 动手前必须过**三重身份复核**（pid + 可执行路径 + 启动时间），
//     对不上就返回错误、一个进程都不碰——外部实例只甄别不接管；
//   - 系统进程（pid ≤ 4）与归墟自身永不入列；
//   - 杀不掉的逐个如实报（failures），不折成成功。
package proctree

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"guixu/internal/platform/windows/procinfo"
)

// KillTree 强杀 target 及其全部后代。target 由调用方从上一轮进程快照带来；
// 本函数现查现杀前会重新核对它的身份，任何一环不可信都不动手。
// 返回 (结束的进程数, 没能结束/跳过个别的说明)。
func KillTree(target procinfo.Process) (int, []string, error) {
	self := uint32(os.Getpid())
	if target.PID == 0 || target.PID == self || target.PID <= 4 {
		return 0, nil, fmt.Errorf("目标进程号不可信（%d），未执行", target.PID)
	}
	if target.Path == "" {
		return 0, nil, fmt.Errorf("目标没有可执行路径可核对（%v），不越权强杀", target.DetailErr)
	}
	fresh, err := procinfo.Query(target.PID)
	if err != nil {
		return 0, nil, fmt.Errorf("停止前复核失败，未执行：%w", err)
	}
	if fresh.Path == "" || !strings.EqualFold(fresh.Path, target.Path) ||
		!fresh.StartedAt.Equal(target.StartedAt) {
		return 0, nil, fmt.Errorf("停止前身份复核不符（路径或启动时间已变/读不到），未执行——这不是确认过的那一份")
	}
	children, err := childMap()
	if err != nil {
		return 0, nil, err
	}
	order := descendants(children, target.PID, self)
	killed, failures := 0, []string{}
	kill := func(pid uint32) {
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return // 已经退了：不算失败，也不冒领强杀成功
		}
		if err != nil {
			failures = append(failures, fmt.Sprintf("pid %d 开不进（%v）", pid, err))
			return
		}
		defer windows.CloseHandle(h)
		if err := windows.TerminateProcess(h, 1); err != nil {
			failures = append(failures, fmt.Sprintf("pid %d 终止失败（%v）", pid, err))
			return
		}
		killed++
	}
	for i := len(order) - 1; i >= 0; i-- { // 先叶后根，防子树被摘走后改嫁
		kill(order[i])
	}
	kill(target.PID)
	return killed, failures, nil
}

func childMap() (map[uint32][]uint32, error) {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("抓进程快照失败: %w", err)
	}
	defer windows.CloseHandle(h)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	children := map[uint32][]uint32{}
	err = windows.Process32First(h, &pe)
	for err == nil {
		children[pe.ParentProcessID] = append(children[pe.ParentProcessID], pe.ProcessID)
		err = windows.Process32Next(h, &pe)
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, fmt.Errorf("读进程快照失败: %w", err)
	}
	return children, nil
}

// descendants 广度收集 target 的全部后代（不含 target 自己），父在子前。
func descendants(children map[uint32][]uint32, target, self uint32) []uint32 {
	var out []uint32
	seen := map[uint32]bool{target: true}
	queue := []uint32{target}
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		for _, child := range children[pid] {
			if child == self || child <= 4 || seen[child] {
				continue
			}
			seen[child] = true
			out = append(out, child)
			queue = append(queue, child)
		}
	}
	return out
}
