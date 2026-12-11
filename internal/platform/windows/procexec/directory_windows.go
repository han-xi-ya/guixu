package procexec

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
	"guixu/internal/platform/windows/pathinfo"
)

func OpenDirectory(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(dir) || !fi.IsDir() || !pathinfo.Plain(fi) {
		return fmt.Errorf("不是可打开的本地安装目录：%s", dir)
	}
	target, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, target, nil, nil, windows.SW_SHOWNORMAL)
}
