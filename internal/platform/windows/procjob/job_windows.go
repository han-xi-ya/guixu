// Package procjob 用 Windows 作业对象把子进程钉在宿主进程上：
// KILL_ON_JOB_CLOSE——宿主句柄一关（正常退出、崩溃、被强杀都一样），
// 内核清光 job 里的整棵进程树。补的是"优雅停止协议只防活着的爸、
// 不防死掉的爸"这个洞（Piik 2.9 实测 stdin EOF 不停）。
//
// 语义注意：成员资格**沿创建继承**——给已启动进程 Assign 之后，它
// 再生出来的孩子（如 Piik 拉起的 cloudflared）自动进同一个 job。
// 所以 Assign 要紧贴进程出生那一刻；若子进程在 Assign 前就spawn了
// 孙进程，那一个会漏网（实测启动后 Piik 要秒级才建隧道子进程，
// 窗口足够；这是 [INFERENCE] 级余量，不是契约）。
//
// 系统若禁嵌套 job（老配置），Create/Assign 报错返回，调用方降级
// 为现状行为即可——安全网失效不该阻断功能本身。
package procjob

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Job 是宿主进程私有的作业对象。Close 之前进程一直受管。
type Job struct {
	handle windows.Handle
}

// Start 建一个"关句柄即杀全树"的作业对象。
func Start() (*Job, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("CreateJobObject：%w", err)
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		h, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("SetInformationJobObject：%w", err)
	}
	return &Job{handle: h}, nil
}

// Assign 把 pid 进程挂进作业。进程必须还活着（刚 Start 的最佳）。
func (j *Job) Assign(pid uint32) error {
	// PROCESS_SET_QUOTA|PROCESS_TERMINATE 是 Assign 的准入门槛。
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return fmt.Errorf("OpenProcess(%d)：%w", pid, err)
	}
	defer windows.CloseHandle(h)
	if err := windows.AssignProcessToJobObject(j.handle, h); err != nil {
		return fmt.Errorf("AssignProcessToJobObject(%d)：%w", pid, err)
	}
	return nil
}

// Close 释放作业句柄；job 里若还有活进程，内核立即终结它们。
func (j *Job) Close() error {
	if j == nil || j.handle == 0 {
		return nil
	}
	err := windows.CloseHandle(j.handle)
	j.handle = 0
	return err
}
