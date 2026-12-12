package procexec

import (
	"fmt"
	"os"
	"os/exec"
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

// OpenFile 用系统关联程序打开普通文件（ShellExecute "open" 语义，
// 与微信 ClawBot"打开入站文件"同一诉求；目录请走 OpenDirectory）。
func OpenFile(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(path) || !fi.Mode().IsRegular() || !pathinfo.Plain(fi) {
		return fmt.Errorf("不是可打开的本地普通文件：%s", path)
	}
	target, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, target, nil, nil, windows.SW_SHOWNORMAL)
}

// RevealFile 在资源管理器中定位文件（/select, 与路径必须同参——explorer 的怪癖）。
func RevealFile(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(path) || !fi.Mode().IsRegular() {
		return fmt.Errorf("不是可定位的本地普通文件：%s", path)
	}
	return exec.Command("explorer.exe", "/select,"+filepath.Clean(path)).Start()
}
