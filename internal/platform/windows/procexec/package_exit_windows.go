package procexec

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"guixu/internal/platform/windows/procinfo"
)

var getProcessFamily = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetPackageFamilyName")

// Match both the publisher-bound family and the current user's logon session.
// The action receives the same verified handle; a recycled PID cannot redirect it.
func packageProcess(p procinfo.Process, image, family string, rights uint32, action func(windows.Handle) error) (bool, error) {
	if family == "" || !strings.EqualFold(filepath.Base(p.Path), image) {
		return false, nil
	}
	matched := false
	err := withVerified(p, rights, func(h windows.Handle) error {
		var session, mine uint32
		if err := windows.ProcessIdToSessionId(p.PID, &session); err != nil {
			return err
		}
		if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &mine); err != nil {
			return err
		}
		if session != mine {
			return nil
		}
		var token windows.Token
		if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token); err != nil {
			return err
		}
		defer token.Close()
		owner, err := token.GetTokenUser()
		if err != nil {
			return err
		}
		me, err := windows.GetCurrentProcessToken().GetTokenUser()
		if err != nil {
			return err
		}
		if !owner.User.Sid.Equals(me.User.Sid) {
			return nil
		}
		var buf [128]uint16
		size := uint32(len(buf))
		if err := getProcessFamily.Find(); err != nil {
			return err
		}
		rc, _, _ := getProcessFamily.Call(uintptr(h), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&buf[0])))
		if rc == 15700 {
			return nil
		} // APPMODEL_ERROR_NO_PACKAGE
		if rc != 0 {
			return syscall.Errno(rc)
		}
		if !strings.EqualFold(windows.UTF16ToString(buf[:]), family) {
			return nil
		}
		matched = true
		if action != nil {
			return action(h)
		}
		return nil
	})
	return matched, err
}

func PackageInstances(image, family string) ([]procinfo.Process, error) {
	rows, err := procinfo.FindByName(image)
	if err != nil {
		return nil, err
	}
	var found []procinfo.Process
	for _, p := range rows {
		if p.DetailErr != nil {
			return nil, fmt.Errorf("PID %d 身份未确认：%w", p.PID, p.DetailErr)
		}
		ok, err := packageProcess(*p, image, family, 0, nil)
		if err != nil {
			return nil, err
		}
		if ok {
			found = append(found, *p)
		}
	}
	return found, nil
}

func EndPackageInstance(p procinfo.Process, image, family string) error {
	ok, err := packageProcess(p, image, family, windows.PROCESS_TERMINATE, func(h windows.Handle) error {
		if err := windows.TerminateProcess(h, 1); err != nil {
			return err
		}
		event, err := windows.WaitForSingleObject(h, uint32((5 * time.Second).Milliseconds()))
		if err != nil {
			return err
		}
		if event != windows.WAIT_OBJECT_0 {
			return errors.New("已请求结束，未确认进程退出")
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("进程身份已变化，未执行退出")
	}
	return nil
}
