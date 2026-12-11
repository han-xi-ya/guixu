package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"guixu/internal/platform/windows/verinfo"
)

type wizardUpdate struct {
	note  string
	final bool
}

func installerCancelled(err error) bool {
	if verinfo.Cancelled(err) {
		return true
	}
	var exit interface{ ExitCode() int }
	if errors.As(err, &exit) {
		switch exit.ExitCode() {
		case 1, 1223, 1602: // NSIS user abort, Win32 cancellation, MSI user exit.
			return true
		}
	}
	return false
}

func monitorInstaller(verify func(context.Context, func(string) error) error, start func(string) (func() error, error), installed func() error, report func(string, bool)) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	var wait func() error
	err := verify(ctx, func(path string) error {
		var err error
		wait, err = start(path)
		return err
	})
	cancel()
	if err == nil {
		report("安装向导已启动，等待退出。", false)
		err = wait()
	}
	switch {
	case installerCancelled(err):
		report("安装已取消，缓存已保留，可重试。", true)
	case err != nil:
		report("安装失败，缓存已保留："+err.Error(), true)
	default:
		if err := installed(); err != nil {
			report("安装复核失败，缓存已保留："+err.Error(), true)
			return
		}
		report("安装已完成，安装记录及可执行文件版本已复核。", true)
	}
}

// Query the localized ProductVersion rather than the numeric fixed fields,
// which cannot distinguish a prerelease from its stable counterpart.
func installerProductMatches(path, target string) bool {
	for _, v := range verinfo.ProductVersions(path) {
		if v == target || (!strings.Contains(target, "-") && strings.Count(target, ".") == 2 && v == target+".0") {
			return true
		}
	}
	return false
}
