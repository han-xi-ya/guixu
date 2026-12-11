package sysinfo

// Snapshot queries each section independently and preserves available facts after partial failures.
func Snapshot() Report {
	var r Report
	collectSection("处理器", &r.CPU, collectCPU, &r.Errors)
	collectSection("内存", &r.Memory, collectMemory, &r.Errors)
	collectSection("操作系统", &r.OS, collectOS, &r.Errors)
	collectSection("整机与固件", &r.Machine, collectMachine, &r.Errors)
	collectSection("显卡", &r.GPUs, collectGPUs, &r.Errors)
	collectSection("显示器", &r.Displays, collectDisplays, &r.Errors)
	collectSection("磁盘卷", &r.Volumes, collectVolumes, &r.Errors)
	collectSection("网络接口", &r.Network, collectNetwork, &r.Errors)
	return r
}

func collectSection[T any](label string, dst *T, query func() (T, error), warnings *[]string) {
	value, err := query()
	*dst = value
	if err != nil {
		*warnings = append(*warnings, label+"："+err.Error())
	}
}
