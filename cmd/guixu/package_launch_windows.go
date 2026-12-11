package main

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"

	"guixu/internal/platform/windows/sysdir"
)

const nanaMainTarget = `shell:AppsFolder\40174MouriNaruto.NanaZip_gnj4mf6z9tkrc!NanaZip.Modern`
const earMainTarget = `shell:AppsFolder\40459File-New-Project.EarTrumpet_725pr5jq8wr8a!EarTrumpet`

func dispatchPackage(ctx context.Context, p windowsPackage, target string, query func(context.Context, windowsPackage) (packageSnapshot, error), launch func(string) error) (string, error) {
	s, err := query(ctx, p)
	if err != nil {
		return "", err
	}
	if target == "" || s.launchTarget(p) != target {
		return "", fmt.Errorf("应用注册已变化，请重新检测")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := launch(target); err != nil {
		return "", err
	}
	return "已向 Windows 提交 " + p.title + " 启动请求。", nil
}

// Delegate shell activation to Explorer rather than loading shell handlers in
// the GUI process during a Viva input frame. Start acknowledges dispatch only.
func launchPackageInExplorer(target string) error {
	if target != nanaMainTarget && target != earMainTarget {
		return fmt.Errorf("不是受支持的应用包主入口")
	}
	dir, err := sysdir.Windows()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(dir, "explorer.exe"), target)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动资源管理器失败：%w", err)
	}
	return cmd.Process.Release()
}
