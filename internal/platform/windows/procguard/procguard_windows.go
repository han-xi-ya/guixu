//go:build windows

// Package procguard 是**进程身份核验与受控终止**：归墟平台层的一个零件。
//
// 端口释放要用"镜像路径 + 创建时间 + 令牌属主 + 会话 + 关键进程位"五件
// 证据认定"这就是刚才那个可杀进程"。检查期间句柄一直持有，PID 复用无法
// 调包。对外只暴露纯 Go 的 Identity（FILETIME 折成 uint64 ticks）。
package procguard

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procIsProcessCritical = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessCritical")

// Identity 是进程身份：镜像完整路径与创建时间（100ns ticks，自 1601）。
type Identity struct {
	Path    string
	Created uint64
}

// Handle 是已打开的进程句柄；用完必须 Close。
type Handle struct {
	h windows.Handle
}

// OpenQuery 以查询权限打开进程（PROCESS_QUERY_LIMITED_INFORMATION）。
func OpenQuery(pid uint32) (*Handle, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return nil, err
	}
	return &Handle{h: h}, nil
}

// OpenTerminate 以查询+终止权限打开进程。
func OpenTerminate(pid uint32) (*Handle, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return nil, err
	}
	return &Handle{h: h}, nil
}

// Close 释放句柄。
func (h *Handle) Close() {
	windows.CloseHandle(h.h)
}

// Inspect 核验进程身份；不合格者返回身份（可能部分填充）与拒绝原因。
func (h *Handle) Inspect(pid uint32) (Identity, error) {
	var id Identity
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h.h, 0, &buf[0], &size); err != nil {
		return id, err
	}
	id.Path = windows.UTF16ToString(buf[:size])
	var created, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h.h, &created, &exit, &kernel, &user); err != nil {
		return id, err
	}
	id.Created = uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
	if pid <= 4 || pid == uint32(os.Getpid()) || !filepath.IsAbs(id.Path) || id.Created == 0 {
		return id, errors.New("系统、自身或未知进程")
	}
	dir, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return id, err
	}
	if strings.HasPrefix(strings.ToLower(filepath.Clean(id.Path)), strings.ToLower(filepath.Clean(dir))+"\\") {
		return id, errors.New("Windows 系统程序")
	}
	switch strings.ToLower(filepath.Base(id.Path)) {
	case "system", "registry", "smss.exe", "csrss.exe", "wininit.exe", "winlogon.exe", "services.exe", "lsass.exe", "svchost.exe", "explorer.exe", "dwm.exe", "sihost.exe", "fontdrvhost.exe", "securityhealthservice.exe", "msmpeng.exe":
		return id, errors.New("受保护进程")
	}
	var session, mine uint32
	if windows.ProcessIdToSessionId(pid, &session) != nil || windows.ProcessIdToSessionId(uint32(os.Getpid()), &mine) != nil || session == 0 || session != mine {
		return id, errors.New("系统或其他会话")
	}
	var tok windows.Token
	if err := windows.OpenProcessToken(h.h, windows.TOKEN_QUERY, &tok); err != nil {
		return id, err
	}
	defer tok.Close()
	owner, err := tok.GetTokenUser()
	if err != nil {
		return id, err
	}
	me, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return id, err
	}
	sid := owner.User.Sid
	if !sid.Equals(me.User.Sid) || sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinLocalServiceSid) || sid.IsWellKnown(windows.WinNetworkServiceSid) {
		return id, errors.New("非个人进程")
	}
	if err := procIsProcessCritical.Find(); err != nil {
		return id, err
	}
	var critical int32
	ok, _, e := procIsProcessCritical.Call(uintptr(h.h), uintptr(unsafe.Pointer(&critical)))
	if ok == 0 {
		return id, e
	}
	if critical != 0 {
		return id, errors.New("关键进程")
	}
	return id, nil
}

// Terminate 结束该进程（exit code 1）。
func (h *Handle) Terminate() error {
	return windows.TerminateProcess(h.h, 1)
}
