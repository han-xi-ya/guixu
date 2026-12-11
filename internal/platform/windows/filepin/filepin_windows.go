//go:build windows

// Package filepin 是**安装缓存的目录钉护与只读打开**：归墟平台层的一个零件。
//
// WithDir 沿父链打开目录句柄（拒绝重解析点/非目录）并在回调期间持有，
// 钉住目录不被改名；OpenRead 以重解析点探测语义返回 *os.File。
package filepin

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// WithDir 把 dir 及其每一级父目录钉住后执行 use。
func WithDir(dir string, use func() error) error {
	open := func() error {
		p, err := windows.UTF16PtrFromString(dir)
		if err != nil {
			return err
		}
		h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(h)
		var info windows.ByHandleFileInformation
		if err := windows.GetFileInformationByHandle(h, &info); err != nil {
			return err
		}
		if info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != windows.FILE_ATTRIBUTE_DIRECTORY {
			return fmt.Errorf("拒绝非普通目录：%s", dir)
		}
		return use()
	}
	if parent := filepath.Dir(dir); parent != dir {
		return WithDir(parent, open)
	}
	return open()
}

// OpenRead 以 GENERIC_READ/共享读打开 path（不跟随重解析点写入者），返回普通文件对象。
func OpenRead(path string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}
