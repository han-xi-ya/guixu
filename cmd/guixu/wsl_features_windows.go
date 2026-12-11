package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

type wslFeatureRunner func(context.Context, string, ...string) (string, error)

const wslVMFeature = "VirtualMachinePlatform"
const wslLinuxFeature = "Microsoft-Windows-Subsystem-Linux"

func featureStates(ctx context.Context, run wslFeatureRunner) ([2]string, error) {
	var states [2]string
	for i, name := range [2]string{wslVMFeature, wslLinuxFeature} {
		out, err := run(ctx, "dism.exe", "/English", "/Online", "/Get-FeatureInfo", "/FeatureName:"+name)
		if err != nil {
			return states, fmt.Errorf("查询 %s：%w", name, err)
		}
		for _, line := range strings.Split(out, "\n") {
			key, value, ok := strings.Cut(line, ":")
			if ok && strings.TrimSpace(key) == "State" {
				states[i] = strings.TrimSpace(value)
				break
			}
		}
		if states[i] == "" {
			return states, fmt.Errorf("%s：没有返回功能状态", name)
		}
	}
	return states, nil
}

func describeFeatureStates(s [2]string) string {
	return wslVMFeature + "：" + s[0] + "\n" + wslLinuxFeature + "：" + s[1]
}

// Accept only explicit stopped rows for every name, never a missing row or
// a localized diagnostic mistaken for an empty list.
func checkFeatureInstances(ctx context.Context, run wslFeatureRunner) error {
	names, err := run(ctx, "wsl.exe", "--list", "--all", "--quiet")
	if err != nil {
		return fmt.Errorf("无法确认实例列表：%w", err)
	}
	verbose, err := run(ctx, "wsl.exe", "--list", "--all", "--verbose")
	if err != nil {
		return fmt.Errorf("无法确认实例状态：%w", err)
	}
	pending := make(map[string]bool)
	for _, line := range strings.Split(names, "\n") {
		if name := strings.TrimSpace(line); name != "" {
			pending[name] = true
		}
	}
	lines := strings.Split(strings.TrimSpace(verbose), "\n")
	header := strings.Join(strings.Fields(lines[0]), " ")
	if header != "NAME STATE VERSION" && header != "名称 状态 版本" {
		return errors.New("无法识别实例状态表，已拒绝禁用")
	}
	for _, line := range lines[1:] {
		row := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "*"))
		fields := strings.Fields(row)
		if len(fields) < 3 {
			return errors.New("实例状态不明确，已拒绝禁用")
		}
		version := fields[len(fields)-1]
		state := fields[len(fields)-2]
		name := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(strings.TrimSuffix(row, version)), state))
		if !pending[name] || (version != "1" && version != "2") || (state != "Stopped" && state != "已停止") {
			return fmt.Errorf("无法确认实例已停止：%s", row)
		}
		delete(pending, name)
	}
	if len(pending) != 0 {
		return errors.New("实例列表与状态不一致，已拒绝禁用")
	}
	return nil
}

func changeFeatureStates(ctx context.Context, run wslFeatureRunner, enable bool) (string, error) {
	states, err := featureStates(ctx, run)
	if err != nil {
		return "", err
	}
	op, want, pending := "/Disable-Feature", "Disabled", "Disable Pending"
	if enable {
		op, want, pending = "/Enable-Feature", "Enabled", "Enable Pending"
	}
	var change [2]bool
	for i, state := range states {
		switch state {
		case want, pending:
		case "Enabled", "Disabled", "Disabled with Payload Removed":
			change[i] = enable || state == "Enabled"
		default:
			return describeFeatureStates(states), errors.New("功能状态不明确或存在相反的待处理变更")
		}
	}
	if !enable && (change[0] || change[1]) {
		if err := checkFeatureInstances(ctx, run); err != nil {
			return describeFeatureStates(states), err
		}
	}
	var applyErr error
	for i, name := range [2]string{wslVMFeature, wslLinuxFeature} {
		if !change[i] {
			continue
		}
		_, err := run(ctx, "dism.exe", "/English", "/Online", op, "/FeatureName:"+name, "/NoRestart")
		var exit *exec.ExitError
		if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 3010) {
			applyErr = fmt.Errorf("%s 变更失败（此前变更不会回滚）：%w", name, err)
			break
		}
	}
	after, err := featureStates(ctx, run)
	if err != nil {
		return "", errors.Join(applyErr, fmt.Errorf("回读失败：%w", err))
	}
	for _, state := range after {
		if applyErr == nil && state != want && state != pending && !(!enable && state == "Disabled with Payload Removed") {
			applyErr = errors.New("回读状态与请求不一致")
		}
	}
	return describeFeatureStates(after), applyErr
}
