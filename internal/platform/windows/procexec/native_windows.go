package procexec

import (
	"fmt"
	"io"

	"golang.org/x/sys/windows"
	"guixu/internal/platform/windows/msgwin"
	"guixu/internal/platform/windows/procinfo"
)

// Query the owner on the connected handle, never on a separate probe connection.
func sendPipeLine(name, line string, pid uint32) error {
	path, err := windows.UTF16PtrFromString(`\\.\pipe\` + name)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(path, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var owner uint32
	if err := windows.GetNamedPipeServerProcessId(h, &owner); err != nil {
		return err
	}
	if pid == 0 || owner != pid {
		return fmt.Errorf("管道服务端不属于目标实例，未发送")
	}
	var n uint32
	if err := windows.WriteFile(h, []byte(line), &n, nil); err != nil {
		return err
	}
	if int(n) != len(line) {
		return io.ErrShortWrite
	}
	return nil
}

// PostResetVerified reports queueing, not the resulting taskbar appearance.
func PostResetVerified(p procinfo.Process, class string, key uintptr) error {
	if key == 0 || class == "" {
		return fmt.Errorf("没有声明状态重设动作")
	}
	return withVerified(p, 0, func(windows.Handle) error {
		hwnd := msgwin.FindByClass(class, p.PID)
		if hwnd == 0 || !msgwin.PostOwned(hwnd, p.PID, 0x0312 /* WM_HOTKEY */, key) {
			return fmt.Errorf("未向目标实例送达重设请求")
		}
		return nil
	})
}
