package main

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

type featureFixture struct {
	states              map[string]string
	names, table        string
	listErr, failSecond bool
	writes              []string
}

func (f *featureFixture) run(ctx context.Context, exe string, args ...string) (string, error) {
	if exe == "wsl.exe" && len(args) == 3 && args[0] == "--list" && args[1] == "--all" {
		if f.listErr {
			return "", errors.New("WSL unavailable")
		}
		switch args[2] {
		case "--quiet":
			return f.names, nil
		case "--verbose":
			return f.table, nil
		}
	}
	if exe != "dism.exe" || len(args) < 4 || args[0] != "/English" || args[1] != "/Online" {
		panic("unexpected command: " + exe + " " + strings.Join(args, " "))
	}
	name := strings.TrimPrefix(args[3], "/FeatureName:")
	state, ok := f.states[name]
	if !ok {
		panic("unexpected feature: " + name)
	}
	if args[2] == "/Get-FeatureInfo" && len(args) == 4 {
		return "Feature Name : " + name + "\r\nState : " + state + "\r\n", nil
	}
	if len(args) != 5 || args[4] != "/NoRestart" {
		panic("unsafe arguments")
	}
	f.writes = append(f.writes, name)
	if f.failSecond && len(f.writes) == 2 {
		return "", errors.New("denied")
	}
	switch args[2] {
	case "/Enable-Feature":
		f.states[name] = "Enable Pending"
	case "/Disable-Feature":
		f.states[name] = "Disabled"
	default:
		panic("unexpected action")
	}
	return "", nil
}

func TestFeatureChangeRefusesUnconfirmedInstances(t *testing.T) {
	for _, tc := range []struct {
		name, names, table string
		listErr            bool
	}{
		{"running", "Ubuntu", "NAME STATE VERSION\n* Ubuntu Running 2", false},
		{"unknown", "Ubuntu", "NAME STATE VERSION\nUbuntu Installing 2", false},
		{"missing", "Ubuntu", "NAME STATE VERSION", false},
		{"unexpected", "", "名称 状态 版本\nUbuntu 已停止 2", false},
		{"diagnostic", "", "WSL update required", false},
		{"empty status", "", "", false},
		{"failed", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := featureFixture{states: map[string]string{wslVMFeature: "Enabled", wslLinuxFeature: "Enabled"}, names: tc.names, table: tc.table, listErr: tc.listErr}
			if _, err := changeFeatureStates(context.Background(), f.run, false); err == nil || len(f.writes) != 0 {
				t.Fatalf("err=%v mutations=%v", err, f.writes)
			}
		})
	}
}

func TestFeatureChangeReadsBackActualStates(t *testing.T) {
	for _, tc := range []struct {
		name, initial, final string
		enable, fail         bool
	}{
		{"enable", "Disabled", "Enable Pending", true, false},
		{"disable", "Enabled", "Disabled", false, false},
		{"partial", "Enabled", "Disabled", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := featureFixture{states: map[string]string{wslVMFeature: tc.initial, wslLinuxFeature: tc.initial}, names: "Lab Linux", table: "NAME STATE VERSION\r\n* Lab Linux   Stopped   2", failSecond: tc.fail, listErr: tc.enable}
			out, err := changeFeatureStates(context.Background(), f.run, tc.enable)
			second := tc.final
			if tc.fail {
				second = tc.initial
			}
			if (err != nil) != tc.fail || out != describeFeatureStates([2]string{tc.final, second}) || !reflect.DeepEqual(f.writes, []string{wslVMFeature, wslLinuxFeature}) {
				t.Fatalf("out=%q err=%v writes=%v", out, err, f.writes)
			}
		})
	}
}
