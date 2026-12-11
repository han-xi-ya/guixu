package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

const removalPS = `WindowsPowerShell\v1.0\powershell.exe`
const wslAppName = "MicrosoftCorporationII.WindowsSubsystemForLinux"
const wslAppFamily = wslAppName + "_8wekyb3d8bbwe"

// RelatedProducts uses the per-machine UpgradeCode from microsoft/WSL msipackage/package.wix.in.
// Never execute an ARP UninstallString or resolve a target by a fuzzy display name.
const removalInventory = `
$ErrorActionPreference='Stop'
$rows=@()
$i=New-Object -ComObject WindowsInstaller.Installer
foreach($code in $i.RelatedProducts('{6D5B792B-1EDC-4DE9-8EAD-201B820F8E82}')){
 if($i.ProductState($code) -ne 5 -or $i.ProductInfo($code,'AssignmentType') -ne '1'){throw 'Unknown MSI installation state/scope'}
 $rows+=@{Kind='MSI';ID=$code;Name=$i.ProductInfo($code,'InstalledProductName');Publisher=$i.ProductInfo($code,'Publisher');Version=$i.ProductInfo($code,'VersionString')}
}
foreach($p in @(Get-AppxPackage -Name 'MicrosoftCorporationII.WindowsSubsystemForLinux' -PackageTypeFilter Main)){
 if($p.Status -ne 'Ok' -or $p.IsDevelopmentMode -or $p.SignatureKind -notin 'Store','System'){throw 'Unverified MSIX signature/state'}
 $rows+=@{Kind='MSIX';ID=$p.PackageFullName;Name=$p.Name;Family=$p.PackageFamilyName;Version=$p.Version.ToString()}
}
ConvertTo-Json -InputObject $rows -Compress
`

type removalPackage struct{ Kind, ID, Name, Publisher, Family, Version string }
type removalRun func(context.Context, string, ...string) (string, error)

var removalGUID = regexp.MustCompile(`(?i)^\{[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\}$`)
var removalVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,3}$`)
var removalAppID = regexp.MustCompile(`^MicrosoftCorporationII\.WindowsSubsystemForLinux_([0-9]+\.[0-9]+\.[0-9]+\.[0-9]+)_(?:x64|arm64|x86|neutral)__8wekyb3d8bbwe$`)

func removalShell(ctx context.Context, run removalRun, script string) (string, error) {
	return run(ctx, removalPS, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
}

func removalRead(ctx context.Context, run removalRun) ([]removalPackage, error) {
	out, err := removalShell(ctx, run, removalInventory)
	if err != nil {
		return nil, err
	}
	var rows []removalPackage
	if err = json.Unmarshal([]byte(out), &rows); err != nil || rows == nil {
		return nil, errors.New("未能读取完整的软件包清单")
	}
	for _, p := range rows {
		verified := false
		switch p.Kind {
		case "MSI":
			verified = p.Name == "Windows Subsystem for Linux" && p.Publisher == "Microsoft Corporation" && removalGUID.MatchString(p.ID) && removalVersion.MatchString(p.Version)
		case "MSIX":
			m := removalAppID.FindStringSubmatch(p.ID)
			verified = p.Name == wslAppName && p.Family == wslAppFamily && m != nil && m[1] == p.Version
		}
		if !verified {
			return nil, errors.New("WSL 软件包身份不明；不执行卸载")
		}
	}
	return rows, nil
}

func removalPreview(ctx context.Context, run removalRun) (removalPackage, error) {
	rows, err := removalRead(ctx, run)
	if err != nil {
		return removalPackage{}, err
	}
	if len(rows) != 1 {
		return removalPackage{}, fmt.Errorf("找到 %d 个本体包，需要唯一且可验证的本体", len(rows))
	}
	out, err := run(ctx, "wsl.exe", "--list", "--running", "--quiet")
	if err != nil {
		return removalPackage{}, fmt.Errorf("无法确认发行版运行状态：%w", err)
	}
	if strings.TrimSpace(out) != "" {
		return removalPackage{}, errors.New("发行版正在运行或状态输出不明；请自行检查并停止后再预览")
	}
	// Also reject live hosts/clients visible outside the current user's distro list.
	_, err = removalShell(ctx, run, `$ErrorActionPreference='Stop'; if(Get-Process | Where-Object { $_.ProcessName -in 'wslhost','wsl','vmmemWSL','wslrelay','vmmem' }){throw 'WSL or virtual machine is active'}`)
	if err != nil {
		return removalPackage{}, fmt.Errorf("不能确认 WSL 已停止：%w", err)
	}
	return rows[0], nil
}

func removalApply(ctx context.Context, run removalRun, confirmed removalPackage) (string, error) {
	return guardWSLSystemChange(func() (string, error) {
		current, err := removalPreview(ctx, run)
		if err != nil {
			return "", err
		}
		if current != confirmed {
			return "", errors.New("本体身份或版本已变化，请重新预览并确认")
		}
		var changeErr error
		reboot := false
		if current.Kind == "MSI" {
			// No runas and no interactive elevation. Require an already elevated token.
			if _, err = removalShell(ctx, run, `$ErrorActionPreference='Stop'; if(-not ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)){throw 'MSI requires an already elevated process'}`); err != nil {
				return "", err
			}
			_, changeErr = run(ctx, "msiexec.exe", "/x", current.ID, "/qn", "/norestart", "MSIRESTARTMANAGERCONTROL=Disable", "MSIRMSHUTDOWN=2")
			var ex *exec.ExitError
			if errors.As(changeErr, &ex) && ex.ExitCode() == 3010 {
				reboot = true
				changeErr = nil
			}
		} else {
			// The exact full name is constrained to removalAppID above; no wildcard/all-users/force.
			_, changeErr = removalShell(ctx, run, `$ErrorActionPreference='Stop'; Remove-AppxPackage -Package '`+current.ID+`' -ErrorAction Stop`)
		}
		left, readErr := removalRead(ctx, run)
		if readErr != nil {
			return "", fmt.Errorf("卸载后回读失败，请手动检查：%w", errors.Join(changeErr, readErr))
		}
		if len(left) != 0 {
			return "", errors.Join(errors.New("回读仍存在 WSL 本体，未确认卸载"), changeErr)
		}
		if changeErr != nil {
			return "", fmt.Errorf("回读未发现本体，但卸载命令报告错误：%w", changeErr)
		}
		msg := "回读未发现本机 WSL MSI 或当前用户的本体 MSIX。"
		if reboot {
			msg += " Windows 报告需要手动重启。"
		}
		return msg, nil
	})
}
