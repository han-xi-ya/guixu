package procexec

import (
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Launch 以 argv（argv[0] 即 exe）拼命令行创建独立进程：
// newConsole=true 时开新控制台；句柄即开即关，不等待、不继承 GUI 的
// 重定向句柄——终端要的是它自己的新控制台。
func Launch(exe string, argv []string, cwd string, newConsole bool) error {
	return launch(exe, argv, cwd, newConsole, nil)
}

// LaunchCLI attaches genuine console standard handles and sets the child's environment only.
func LaunchCLI(exe, cwd string, env []string) error {
	return launch(exe, []string{exe}, cwd, true, env)
}

func launch(exe string, argv []string, cwd string, newConsole bool, env []string) error {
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
	var environment *uint16
	if env != nil {
		block := make([]uint16, 0, 4096)
		for _, entry := range env {
			if strings.IndexByte(entry, 0) >= 0 {
				return windows.ERROR_INVALID_PARAMETER
			}
			for _, r := range entry {
				block = utf16.AppendRune(block, r)
			}
			block = append(block, 0)
		}
		if len(block) == 0 {
			block = append(block, 0)
		}
		block = append(block, 0)
		environment = &block[0]
		flags |= windows.CREATE_UNICODE_ENVIRONMENT
	}
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(app, cmdLine, nil, nil, false, flags, environment, dir, &si, &pi); err != nil {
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
