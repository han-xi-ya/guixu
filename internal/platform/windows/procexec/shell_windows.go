package procexec

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Launch 以 argv（argv[0] 即 exe）拼命令行创建独立进程：
// newConsole=true 时开新控制台；句柄即开即关，不等待、不继承 GUI 的
// 重定向句柄——终端要的是它自己的新控制台。
func Launch(exe string, argv []string, cwd string, newConsole bool) error {
	var flags uint32
	if newConsole {
		flags = windows.CREATE_NEW_CONSOLE
	}
	app, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	cmdLine, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(argv))
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(cwd)
	if err != nil {
		return err
	}
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(app, cmdLine, nil, nil, false, flags, nil, dir, &si, &pi); err != nil {
		return err
	}
	windows.CloseHandle(pi.Thread)
	windows.CloseHandle(pi.Process)
	return nil
}

// OpenShell 把 shell 目标（appsfolder 激活 URI、ms-settings:、https: 等）
// 交给系统外壳激活，不在本进程加载外壳处理器。
func OpenShell(target string) error {
	path, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, path, nil, nil, windows.SW_SHOWNORMAL)
}
