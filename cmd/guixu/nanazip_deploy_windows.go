package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"guixu/internal/platform/windows/sysdir"
)

// The expected version is captured when the user chooses an action. Re-check
// inside the same PowerShell invocation, after the potentially long download.
func nanaDeploy(ctx context.Context, p windowsPackage, before string, target nanaRelease, confirmed bool) (string, error) {
	current, valid := nanaVersion(before)
	if before != "" && !valid {
		return "", fmt.Errorf("无法识别当前版本 %q", before)
	}
	remove := target.version == ""
	downgrade := !remove && current > target.order
	if (remove || downgrade) && !confirmed {
		return "", fmt.Errorf("请确认此操作")
	}
	if before == target.version {
		return "", fmt.Errorf("当前已是目标状态")
	}
	var path string
	if !remove {
		cache, err := nanaCachePath(target)
		if err != nil {
			return "", err
		}
		tmp, err := os.CreateTemp("", "guixu-nanazip-*.msixbundle")
		if err != nil {
			return "", err
		}
		path = tmp.Name()
		defer os.Remove(path)
		err = nanaCachedCopy(cache, target, tmp)
		if errors.Is(err, os.ErrNotExist) {
			body, fetchErr := nanaGet(ctx, target.url())
			if fetchErr != nil {
				tmp.Close()
				return "", fetchErr
			}
			defer body.Close()
			err = target.copyVerified(tmp, body)
		}
		closeErr := tmp.Close()
		if err != nil {
			return "", err
		}
		if closeErr != nil {
			return "", closeErr
		}
		if err := nanaInspect(path, target.version); err != nil {
			return "", fmt.Errorf("部署前检查：%w", err)
		}
	}

	dir, err := sysdir.System()
	if err != nil {
		return "", err
	}
	script := `$ErrorActionPreference='Stop'
[Console]::OutputEncoding=[System.Text.UTF8Encoding]::new($false)
$p=Get-AppxPackage -Name '40174MouriNaruto.NanaZip' | Where-Object PackageFamilyName -eq '40174MouriNaruto.NanaZip_gnj4mf6z9tkrc' | Select-Object -First 1
if ([string]$p.Version -ne [string]$env:GUIXU_NANA_BEFORE) { throw 'Installed version changed; refresh and retry.' }
`
	switch {
	case remove:
		script += "Remove-AppxPackage -Package $p.PackageFullName"
	case downgrade:
		script += "Add-AppxPackage -Path $env:GUIXU_NANA_PATH -ForceUpdateFromAnyVersion"
	default:
		script += "Add-AppxPackage -Path $env:GUIXU_NANA_PATH"
	}
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(cmd.Environ(), "GUIXU_NANA_BEFORE="+before, "GUIXU_NANA_PATH="+path)
	output, commandErr := cmd.CombinedOutput()
	if commandErr != nil {
		commandErr = fmt.Errorf("Windows 部署：%w %s", commandErr, strings.TrimSpace(string(output)))
	}
	s, err := packageReadback(ctx, p, commandErr, queryWindowsPackage)
	if err != nil {
		return "", err
	}
	return nanaVerifyResult(p, s, target.version)
}

func nanaVerifyResult(p windowsPackage, s packageSnapshot, want string) (string, error) {
	if s.Version != want || (want != "" && s.Family != p.family) {
		return "", fmt.Errorf("回读未达到目标状态：期望版本 %q，读取到 %q", want, s.Version)
	}
	if want == "" {
		return "已回读确认：当前用户已卸载 NanaZip。", nil
	}
	return "已回读确认：当前用户 NanaZip " + want + "。", nil
}
