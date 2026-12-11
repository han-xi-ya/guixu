package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestUSBAbsentBindingUsesGUID(t *testing.T) {
	d := wslUSBDevice{PersistedGuid: "01234567-1234-abcd-5678-123456789abc"}
	if !slices.Equal(d.args("解绑"), []string{"unbind", "--guid", d.PersistedGuid}) {
		t.Fatal("missing absent-device unbind")
	}
	for _, op := range []string{"附加", "分离", "绑定"} {
		if d.args(op) != nil {
			t.Fatalf("absent device allows %s", op)
		}
	}
}

func TestUSBActionsFailClosed(t *testing.T) {
	for _, d := range []wslUSBDevice{
		{BusID: "1-2", InstanceID: "device", State: "unknown"},
		{BusID: "1-2 --force", InstanceID: "device"},
		{BusID: "1-2"},
		{PersistedGuid: "--all"},
	} {
		for _, op := range []string{"附加", "分离", "绑定", "解绑"} {
			if d.args(op) != nil {
				t.Fatalf("%+v allows %s", d, op)
			}
		}
	}
}

func TestUSBRefreshRecovery(t *testing.T) {
	for _, step := range []struct {
		output string
		err    error
		want   string
		count  int
	}{
		{"", errUSBNotInstalled, "未检测到 usbipd-win", 0},
		{"", errors.New("access denied"), "不可用：access denied", 0},
		{`{}`, nil, "不可用", 0},
		{`{"Devices":[]}`, nil, "未发现 USB 设备", 0},
		{`{"Devices":[{"BusId":"1-2","Description":"fixture"}]}`, nil, "本机设备记录：1", 1},
	} {
		rows, err := usbReadDevices(func(args ...string) ([]byte, error) {
			if !slices.Equal(args, []string{"state"}) {
				t.Fatalf("refresh issued %q", args)
			}
			return []byte(step.output), step.err
		})
		if got := usbDeviceStatus(rows, err); !strings.Contains(got, step.want) || len(rows) != step.count {
			t.Fatalf("refresh: %q, rows=%v; want %q and %d rows", got, rows, step.want, step.count)
		}
	}
}
