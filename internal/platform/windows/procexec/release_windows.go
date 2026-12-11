package procexec

import (
	"fmt"
	"net/url"

	"golang.org/x/sys/windows"
)

// OpenRelease opens an HTTPS GitHub page using the registered browser, without a command shell.
func OpenRelease(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil {
		return fmt.Errorf("无效的 GitHub 发布页地址")
	}
	target, err := windows.UTF16PtrFromString(raw)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, target, nil, nil, windows.SW_SHOWNORMAL)
}
