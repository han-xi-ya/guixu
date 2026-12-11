//go:build windows

// Package service 是**Windows 服务状态读取**：归墟平台层的一个零件。
//
// 只读语义：SC_MANAGER_CONNECT + SERVICE_QUERY_STATUS，不启停、不配置服务。
package service

import (
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

// ProcessID 返回名为 name 的服务当前的宿主进程号（未运行则为 0）。
func ProcessID(name string) (uint32, error) {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return 0, err
	}
	defer windows.CloseServiceHandle(scm)
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	h, err := windows.OpenService(scm, n, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return 0, err
	}
	defer windows.CloseServiceHandle(h)
	svc := mgr.Service{Handle: h}
	state, err := svc.Query()
	if err != nil {
		return 0, err
	}
	return state.ProcessId, nil
}
