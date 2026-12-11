package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"guixu/internal/platform/windows/sysdir"
)

func wslRevealFile(path string) error {
	return wslRevealFileWith(path, wslSelectInExplorer)
}

func wslRevealFileWith(path string, selectFile func(string) error) error {
	if !filepath.IsAbs(path) {
		return errors.New("定位文件需要绝对路径")
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("文件已移走或删除：%s", path)
	}
	if err != nil {
		return fmt.Errorf("无法检查文件：%w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("该路径不再是普通文件：%s", path)
	}
	if err := selectFile(filepath.Clean(path)); err != nil {
		return fmt.Errorf("无法在资源管理器中定位文件：%w", err)
	}
	return nil
}

func wslSelectInExplorer(path string) error {
	dir, err := sysdir.Windows()
	if err != nil {
		return err
	}
	exe := filepath.Join(dir, "explorer.exe")
	// Explorer expects /select,"path", including quotes for paths containing commas.
	// A Windows filename cannot contain a quote; path was checked by os.Stat.
	proc, err := os.StartProcess(exe, nil, &os.ProcAttr{
		Sys: &syscall.SysProcAttr{CmdLine: `"` + exe + `" /select,"` + path + `"`},
	})
	if err != nil {
		return err
	}
	return proc.Release()
}
