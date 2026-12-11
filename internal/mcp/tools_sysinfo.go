package mcp

import (
	"context"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	machineinfo "guixu/internal/platform/windows/sysinfo"
)

// machinePayload 把一份档案快照折进模型可见载荷，两档口径与界面同源：
// overview 只给"这台机器是什么"的头条事实（联网接口只留活动项、卷只留容量水位），
// full 附上各段明细（驱动日期、卷标、MAC/MTU、含环回与断开的全部接口等）。
// 段级采集告警（Report.Errors）两档都如实透出，不演"全量成功"。
func machinePayload(r machineinfo.Report, full bool) resultPayload {
	machine := resultPayload{
		"hostname":     r.Machine.Hostname,
		"manufacturer": r.Machine.Manufacturer,
		"model":        r.Machine.Model,
	}
	if full {
		machine["biosVendor"] = r.Machine.BIOSVendor
		machine["biosVersion"] = r.Machine.BIOSVersion
		machine["systemSku"] = r.Machine.SystemSKU
	}
	os := resultPayload{
		"product": r.OS.ProductName,
		"edition": r.OS.Edition,
		"version": r.OS.Version,
		"build":   r.OS.Build,
		"uptime":  r.OS.Uptime,
	}
	if full {
		os["installDate"] = r.OS.InstallDate
		os["is64Bit"] = r.OS.Is64Bit
		os["uptimeSeconds"] = r.OS.UptimeSeconds
	}
	cpu := resultPayload{
		"name":     r.CPU.Name,
		"cores":    r.CPU.Cores,
		"logical":  r.CPU.Logical,
		"speedMHz": r.CPU.SpeedMHz,
	}
	if full {
		cpu["vendor"] = r.CPU.Vendor
		cpu["sockets"] = r.CPU.Sockets
	}
	memory := resultPayload{
		"totalBytes":     r.Memory.TotalBytes,
		"availableBytes": r.Memory.AvailableBytes,
		"loadPercent":    r.Memory.LoadPercent,
	}
	if full {
		memory["commitTotal"] = r.Memory.CommitTotal
		memory["commitLimit"] = r.Memory.CommitLimit
	}

	gpus := make([]resultPayload, 0, len(r.GPUs))
	for _, g := range r.GPUs {
		row := resultPayload{"desc": g.Desc, "driverVersion": g.DriverVersion}
		if full {
			row["provider"] = g.Provider
			row["driverDate"] = g.DriverDate
		}
		gpus = append(gpus, row)
	}
	displays := make([]resultPayload, 0, len(r.Displays))
	for _, d := range r.Displays {
		row := resultPayload{
			"width": d.Width, "height": d.Height,
			"refreshHz": d.RefreshHz, "primary": d.Primary,
		}
		if full {
			row["name"] = d.Name
			row["colorBits"] = d.ColorBits
		}
		displays = append(displays, row)
	}
	volumes := make([]resultPayload, 0, len(r.Volumes))
	for _, v := range r.Volumes {
		// overview 只报本地固定盘的水位；可移动/网络/光驱留在 full（"这台机器插着什么"）。
		if !full && v.Type != "fixed" {
			continue
		}
		row := resultPayload{"letter": v.Letter, "type": v.Type, "totalBytes": v.TotalBytes, "freeBytes": v.FreeBytes}
		if full {
			row["label"] = v.Label
			row["fileSystem"] = v.FileSystem
		}
		volumes = append(volumes, row)
	}
	network := make([]resultPayload, 0, len(r.Network))
	for _, n := range r.Network {
		// overview 口径：只列联网且非环回的接口（hanxi 同款"联网接口"收口）。
		if !full && (!n.Up || n.Loopback) {
			continue
		}
		row := resultPayload{"name": n.Name, "up": n.Up, "addresses": n.Addresses}
		if full {
			row["mac"] = n.MAC
			row["mtu"] = n.MTU
			row["loopback"] = n.Loopback
		}
		network = append(network, row)
	}

	return resultPayload{
		"machine":  machine,
		"os":       os,
		"cpu":      cpu,
		"memory":   memory,
		"gpus":     gpus,
		"displays": displays,
		"volumes":  volumes,
		"network":  network,
		"warnings": r.Errors,
	}
}

// sysinfoHandler 组 guixu_sysinfo 的处理器；每次调用现采快照（档案里
// 内存水位、开机时长都是实时项，缓存等于编旧事实）。
func sysinfoHandler(snapshot func() machineinfo.Report) server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		mode := req.GetString("mode", "overview")
		switch mode {
		case "overview", "full":
		default:
			return mcp.NewToolResultErrorf("mode 只认 overview 或 full，收到 %q", mode), nil
		}
		payload := machinePayload(snapshot(), mode == "full")
		payload["mode"] = mode
		return textResult(payload)
	}
}

// sysinfoTool 声明软硬件档案工具（只读：注册表/WinAPI 直读 + 标准库枚举，
// 不联网、不改任何东西）。
func sysinfoTool() mcp.Tool {
	return mcp.NewTool(toolSysinfo,
		mcp.WithDescription("本机软硬件档案快照（只读，纯本机注册表与系统调用，不联网）："+
			"整机/操作系统/CPU/内存/显卡/显示器/磁盘卷/网络接口逐段独立采集，单段失败以 warnings 如实透出。"+
			"mode=overview（默认）给各段头条事实（卷只报固定盘水位、接口只报联网项）；"+
			"mode=full 附全部明细（驱动日期、卷标文件系统、MAC/MTU 与全量接口）。"),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
		mcp.WithString("mode", mcp.Enum("overview", "full"),
			mcp.Description("分档：overview=头条摘要（默认），full=全量明细")),
	)
}
