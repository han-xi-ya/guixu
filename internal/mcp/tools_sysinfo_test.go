package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	machineinfo "guixu/internal/platform/windows/sysinfo"
)

func sampleReport() machineinfo.Report {
	return machineinfo.Report{
		Machine:  machineinfo.MachineInfo{Hostname: "DESK", Manufacturer: "LENOVO", Model: "M900", BIOSVendor: "American Megatrends", SystemSKU: "SKU-1"},
		OS:       machineinfo.OSInfo{ProductName: "Windows 11 Pro", Edition: "Pro", Version: "23H2", Build: "22631.4317", Uptime: "3天2小时", UptimeSeconds: 266400, Is64Bit: true},
		CPU:      machineinfo.CPUInfo{Name: "i5-12500", Vendor: "GenuineIntel", Cores: 6, Logical: 12, Sockets: 1, SpeedMHz: 3000},
		Memory:   machineinfo.MemoryInfo{TotalBytes: 34359738368, AvailableBytes: 8589934592, LoadPercent: 75, CommitTotal: 40000, CommitLimit: 50000},
		GPUs:     []machineinfo.GPUInfo{{Desc: "UHD 730", Provider: "Intel", DriverVersion: "31.0.101.2121", DriverDate: "2024-05-01"}},
		Displays: []machineinfo.DisplayInfo{{Name: `\\.\DISPLAY1`, Width: 2560, Height: 1440, RefreshHz: 165, ColorBits: 32, Primary: true}},
		Volumes: []machineinfo.VolumeInfo{
			{Letter: "C:", Type: "fixed", TotalBytes: 512 << 30, FreeBytes: 100 << 30, Label: "System", FileSystem: "NTFS"},
			{Letter: "E:", Type: "removable", TotalBytes: 32 << 30, FreeBytes: 8 << 30},
		},
		Network: []machineinfo.NetInfo{
			{Name: "WLAN", Up: true, MAC: "AA:BB:CC:DD:EE:FF", MTU: 1500, Addresses: []string{"192.168.50.20"}},
			{Name: "Loopback Pseudo", Up: true, Loopback: true, Addresses: []string{"127.0.0.1"}},
			{Name: "以太网", Up: false},
		},
		Errors: []string{"显卡：演示告警"},
	}
}

func callSysinfo(t *testing.T, args map[string]any) (resultPayload, error) {
	t.Helper()
	h := sysinfoHandler(func() machineinfo.Report { return sampleReport() })
	res, err := h(t.Context(), mcpCallReq(args))
	if err != nil {
		t.Fatalf("handler 返回错误：%v", err)
	}
	text, terr := resultText(res)
	if terr != nil {
		return nil, terr
	}
	var payload resultPayload
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("结果不是合法 JSON：%v", err)
	}
	return payload, nil
}

func TestSysinfoModes(t *testing.T) {
	tests := []struct {
		name     string
		mode     string // "" = 不传
		wantMode string
		check    func(t *testing.T, p resultPayload)
	}{
		{
			name:     "默认 overview",
			wantMode: "overview",
			check: func(t *testing.T, p resultPayload) {
				os := p["os"].(map[string]any)
				if os["product"] != "Windows 11 Pro" || os["uptime"] != "3天2小时" {
					t.Errorf("os 头条不对：%v", os)
				}
				if _, has := os["uptimeSeconds"]; has {
					t.Error("overview 不该带明细 uptimeSeconds")
				}
				vols := p["volumes"].([]any)
				if len(vols) != 1 || vols[0].(map[string]any)["letter"] != "C:" {
					t.Errorf("overview 卷应只报固定盘：%v", vols)
				}
				nets := p["network"].([]any)
				if len(nets) != 1 || nets[0].(map[string]any)["name"] != "WLAN" {
					t.Errorf("overview 接口应只报联网非环回：%v", nets)
				}
			},
		},
		{
			name:     "full 全量明细",
			mode:     "full",
			wantMode: "full",
			check: func(t *testing.T, p resultPayload) {
				machine := p["machine"].(map[string]any)
				if machine["biosVendor"] != "American Megatrends" || machine["systemSku"] != "SKU-1" {
					t.Errorf("full 应带 BIOS 明细：%v", machine)
				}
				if len(p["volumes"].([]any)) != 2 || len(p["network"].([]any)) != 3 {
					t.Error("full 应报全部卷与全部接口")
				}
				nets := p["network"].([]any)
				if nets[0].(map[string]any)["mac"] != "AA:BB:CC:DD:EE:FF" {
					t.Errorf("full 接口应带 MAC：%v", nets[0])
				}
			},
		},
		{
			name: "坏 mode 拒",
			mode: "everything",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			args := map[string]any{}
			if tc.mode != "" {
				args["mode"] = tc.mode
			}
			payload, err := callSysinfo(t, args)
			if tc.wantMode == "" {
				if err == nil || !strings.Contains(err.Error(), "overview 或 full") {
					t.Fatalf("坏 mode 应报两档指引，got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("不该出错：%v", err)
			}
			if payload["mode"] != tc.wantMode {
				t.Errorf("mode 回执不对：%v", payload["mode"])
			}
			if warn, _ := json.Marshal(payload["warnings"]); !strings.Contains(string(warn), "演示告警") {
				t.Errorf("段级采集告警必须如实透出：%v", payload["warnings"])
			}
			tc.check(t, payload)
		})
	}
}

func TestSysinfoToolDeclaration(t *testing.T) {
	tool := sysinfoTool()
	if tool.Name != toolSysinfo {
		t.Errorf("工具名不对：%s", tool.Name)
	}
	if tool.Annotations.ReadOnlyHint == nil || !*tool.Annotations.ReadOnlyHint {
		t.Error("sysinfo 必须申报只读")
	}
	schema, _ := json.Marshal(tool.InputSchema)
	if !strings.Contains(string(schema), "overview") || !strings.Contains(string(schema), "full") {
		t.Errorf("mode 枚举应进 schema：%s", schema)
	}
}
