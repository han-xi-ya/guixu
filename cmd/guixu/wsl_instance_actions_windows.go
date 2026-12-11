package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"guixu/internal/platform/windows/procexec"
	"guixu/internal/platform/windows/sysdir"
)

func wslInstanceAction(ctx context.Context, op, name, base string) (string, error) {
	return performInstanceAction(ctx, op, name, base, lifecycleLocations, launchInstanceWindow, lifecycleRun)
}

func performInstanceAction(ctx context.Context, op, name, base string, locations func() (map[string]string, error), launch func(string, string) error, run func(context.Context, string, ...string) (string, error)) (string, error) {
	// The name is both a CLI operand and a single UNC share component.
	if !instanceID.MatchString(name) || strings.HasSuffix(name, ".") || !filepath.IsLocal(name) {
		return "", errors.New("实例名不是安全的单一路径组件")
	}
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		loc, err := locations()
		if err != nil {
			return err
		}
		if base == "" || loc[name] != base {
			return errors.New("所选实例已变化，请刷新")
		}
		return ctx.Err()
	}
	if err := check(); err != nil {
		return "", err
	}
	switch op {
	case "打开终端", "打开文件夹":
		if err := launch(op, name); err != nil {
			return "", err
		}
		return "已请求" + op, nil
	case "重启":
		if _, err := run(ctx, "wsl.exe", "--terminate", name); err != nil {
			return "", fmt.Errorf("终止实例：%w", err)
		}
		if err := check(); err != nil {
			return "", err
		}
		if _, err := run(ctx, "wsl.exe", "--distribution", name, "--exec", "/bin/sh", "-c", "nohup sleep infinity </dev/null >/dev/null 2>&1 &"); err != nil {
			return "", fmt.Errorf("重新启动实例：%w", err)
		}
		if err := check(); err != nil {
			return "", err
		}
		if _, err := run(ctx, "wsl.exe", "--distribution", name, "--exec", "/bin/true"); err != nil {
			return "", fmt.Errorf("实例响应探测失败：%w", err)
		}
		return "所选实例已重启，响应探测成功", nil
	default:
		return "", errors.New("未知实例操作")
	}
}

func launchInstanceWindow(op, name string) error {
	dir, err := sysdir.System()
	if err != nil {
		return err
	}
	exe := filepath.Join(dir, "wsl.exe")
	args := []string{exe, "--distribution", name}
	newConsole := true
	if op == "打开文件夹" {
		dir, err = sysdir.Windows()
		if err != nil {
			return err
		}
		exe = filepath.Join(dir, "explorer.exe")
		args = []string{exe, `\\wsl.localhost\` + name + `\`}
		newConsole = false
	}
	return procexec.Launch(exe, args, dir, newConsole)
}
