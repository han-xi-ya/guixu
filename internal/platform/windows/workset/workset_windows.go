//go:build windows

// Package workset 把工作集交还系统：托盘/最小化驻留时，任务管理器里的
// 占用数字不该一直挂着图形面的历史高点。页面页出后再访问会页回，代价是
// 一次轻微的换页——对"收起即待机"的驻留场景是合算的。
package workset

import (
	"syscall"
)

var (
	psapi            = syscall.NewLazyDLL("psapi.dll")
	emptyWorkingSet  = psapi.NewProc("EmptyWorkingSet")
	getCurrentProcess = syscall.NewLazyDLL("kernel32.dll").NewProc("GetCurrentProcess")
)

// Trim 请求系统回收本进程可换出的工作集页；失败静默（这是礼貌请求，
// 不是功能依赖——成败都不影响正确性）。
func Trim() {
	h, _, _ := getCurrentProcess.Call()
	// 返回值非零 = 成功；这里不看结果。
	emptyWorkingSet.Call(h)
}
