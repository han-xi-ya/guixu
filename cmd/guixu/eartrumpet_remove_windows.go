package main

import (
	"context"
	"fmt"
	"guixu/internal/platform/windows/sysdir"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func earRemove(ctx context.Context, p windowsPackage, v string, remove func(context.Context, string) error, query func(context.Context, windowsPackage) (packageSnapshot, error)) (string, error) {
	if _, ok := nanaVersion(v); !ok || p.family != "40459File-New-Project.EarTrumpet_725pr5jq8wr8a" {
		return "", fmt.Errorf("无有效的直装版卸载目标")
	}
	before, err := query(ctx, p)
	if err != nil {
		return "", err
	}
	if before.Version != v || before.Family != p.family {
		return "", fmt.Errorf("直装版已变化，请重新检测并确认")
	}
	commandErr := remove(ctx, v)
	after, err := packageReadback(ctx, p, commandErr, query)
	if err != nil {
		return "", err
	}
	if after.Family != "" || after.Version != "" {
		return "", fmt.Errorf("直装版仍有注册记录，请重新检测")
	}
	return "已回读确认：当前用户的 EarTrumpet 直装版已卸载。", nil
}

func earRemoveRegistered(ctx context.Context, v string) error {
	dir, err := sysdir.System()
	if err != nil {
		return err
	}
	const script = `$ErrorActionPreference='Stop'
[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false)
$p=@(Get-AppxPackage -Name '40459File-New-Project.EarTrumpet' | Where-Object PackageFamilyName -eq '40459File-New-Project.EarTrumpet_725pr5jq8wr8a')
if ($p.Count -ne 1 -or [string]$p[0].Version -ne $env:GUIXU_EAR_VERSION) { throw 'Direct package changed, refresh and retry.' }
Remove-AppxPackage -Package $p[0].PackageFullName`
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(cmd.Environ(), "GUIXU_EAR_VERSION="+v)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("Windows 卸载失败：%w %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
