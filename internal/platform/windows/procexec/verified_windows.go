package procexec

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"guixu/internal/platform/windows/msgwin"
	"guixu/internal/platform/windows/procinfo"
)

// Keep the verified process object open until delivery and any exit wait finish.
func withVerified(p procinfo.Process, rights uint32, action func(windows.Handle) error) error {
	rights |= windows.SYNCHRONIZE | windows.PROCESS_QUERY_LIMITED_INFORMATION
	h, err := windows.OpenProcess(rights, false, p.PID)
	if err != nil {
		return fmt.Errorf("无法打开 PID %d：%w", p.PID, err)
	}
	defer windows.CloseHandle(h)
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return err
	}
	if p.PID == 0 || p.Path == "" || !strings.EqualFold(filepath.Clean(p.Path), imageOf(h, "")) || !time.Unix(0, created.Nanoseconds()).Equal(p.StartedAt) {
		return ErrPIDRecycled
	}
	return action(h)
}

func StopVerified(p procinfo.Process, class, pipe, line string, force bool, wait time.Duration) error {
	var rights uint32
	if force {
		rights = windows.PROCESS_TERMINATE
	}
	return withVerified(p, rights, func(h windows.Handle) error {
		if force {
			if err := windows.TerminateProcess(h, 1); err != nil {
				return err
			}
		} else if pipe != "" {
			if strings.HasSuffix(pipe, "{sid}") {
				u, err := windows.GetCurrentProcessToken().GetTokenUser()
				if err != nil {
					return err
				}
				pipe = strings.TrimSuffix(pipe, "{sid}") + u.User.Sid.String()
			}
			if err := sendPipeLine(pipe, line, p.PID); err != nil {
				return fmt.Errorf("退出请求未送达：%w", err)
			}
		} else {
			hwnd := msgwin.FindByClass(class, p.PID)
			if hwnd == 0 {
				return fmt.Errorf("PID %d 没有可接收退出请求的消息窗口", p.PID)
			}
			if !msgwin.PostOwned(hwnd, p.PID, msgwin.WMClose, 0) {
				return fmt.Errorf("退出请求未送达 PID %d，请检查管理员权限", p.PID)
			}
		}
		event, err := windows.WaitForSingleObject(h, uint32(wait.Milliseconds()))
		if err != nil {
			return err
		}
		if event != windows.WAIT_OBJECT_0 {
			return fmt.Errorf("请求已送达，但未确认 PID %d 退出", p.PID)
		}
		return nil
	})
}
