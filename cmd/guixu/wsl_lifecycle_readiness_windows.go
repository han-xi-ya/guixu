package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"
	machineinfo "guixu/internal/platform/windows/sysinfo"
)

type lifecycleCheck struct {
	label string
	read  func(context.Context) (string, error)
	job   ipJob[string]
}

type lifecycleChecks []lifecycleCheck

func (rows lifecycleChecks) start(wake func()) {
	for i := range rows {
		rows[i].job.start(wake, 20*time.Second, rows[i].read)
	}
}

func (rows lifecycleChecks) poll() bool {
	busy := false
	for i := range rows {
		rows[i].job.poll()
		busy = busy || rows[i].job.done != nil
	}
	return busy
}

func lifecycleRebootMarkers(_ context.Context) (string, error) {
	var found []string
	for _, path := range []string{
		`SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\RebootPending`,
		`SOFTWARE\Microsoft\Windows\CurrentVersion\WindowsUpdate\Auto Update\RebootRequired`,
	} {
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE|registry.WOW64_64KEY)
		if errors.Is(err, registry.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("%s：%w", path, err)
		}
		key.Close()
		found = append(found, path)
	}
	if len(found) == 0 {
		return "未发现 CBS 或 Windows Update 待重启标记", nil
	}
	return "检测到待重启标记：" + strings.Join(found, "；"), nil
}

func lifecycleReadiness(run func(context.Context, string, ...string) (string, error), locations func(context.Context) (string, error)) lifecycleChecks {
	command := func(exe string, args ...string) func(context.Context) (string, error) {
		return func(ctx context.Context) (string, error) {
			out, err := run(ctx, exe, args...)
			if err == nil && strings.TrimSpace(out) == "" {
				return "", errors.New("未返回检查结果")
			}
			return out, err
		}
	}
	ps := func(script string) func(context.Context) (string, error) {
		return command(`WindowsPowerShell\v1.0\powershell.exe`, "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'; "+script)
	}
	feature := func(name string) func(context.Context) (string, error) {
		return ps(`$f=Get-CimInstance Win32_OptionalFeature -Filter "Name='` + name + `'"; switch ($f.InstallState) { 1 {'Enabled'} 2 {'Disabled'} 3 {'Absent'} default {throw 'Feature state unavailable'} }`)
	}
	rows := lifecycleChecks{
		{label: "Windows 构建", read: func(context.Context) (string, error) {
			return fmt.Sprintf("Build %d · %s", machineinfo.BuildNumber(), runtime.GOARCH), nil
		}},
		{label: "硬件虚拟化", read: ps(`$cs=Get-CimInstance Win32_ComputerSystem; $cpu=Get-CimInstance Win32_Processor | Select-Object -First 1; if ($null -eq $cs.HypervisorPresent -and $null -eq $cpu.VirtualizationFirmwareEnabled) {throw 'Virtualization state unavailable'}; "Hypervisor: $($cs.HypervisorPresent) / Firmware VT: $($cpu.VirtualizationFirmwareEnabled)"`)},
		{label: "虚拟机平台", read: feature("VirtualMachinePlatform")},
		{label: "Linux 子系统可选功能", read: feature("Microsoft-Windows-Subsystem-Linux")},
		{label: "待重启标记", read: lifecycleRebootMarkers},
		{label: "WSL 本体版本", read: command("wsl.exe", "--version")},
		{label: "WSL 状态", read: command("wsl.exe", "--status")},
		{label: "本机发行版（* 为默认）", read: command("wsl.exe", "--list", "--verbose")},
		{label: "发行版实际位置", read: locations},
	}
	for i := range rows {
		rows[i].job.status = "未检查"
	}
	return rows
}
