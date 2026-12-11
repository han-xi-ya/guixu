package pathinfo

import "golang.org/x/sys/windows"

// RemoveDir 删除空目录（RemoveDirectory 语义：非空即失败）。
func RemoveDir(dir string) error {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	return windows.RemoveDirectory(p)
}
