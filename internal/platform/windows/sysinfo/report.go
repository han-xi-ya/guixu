package sysinfo

// MachineInfo 整机与固件档案（注册表 HARDWARE\DESCRIPTION\System\BIOS 直读，
// 无需 WMI 的机型号路径）。
type MachineInfo struct {
	Hostname     string
	Manufacturer string // OEM（联想/戴尔/组装件为主板厂）
	Model        string // 整机型号 / 主板型号回落
	BIOSVendor   string // BIOS 厂商（LENOVO/American Megatrends…）
	BIOSVersion  string // BIOS 版本串

	SystemSKU string
}

// OSInfo 操作系统档案。ProductName 经构建号规一（注册表在 Win11 上仍写
// "Windows 10 ..."的已知事实，规一逻辑带单测锁死）。
type OSInfo struct {
	ProductName   string
	Edition       string
	Version       string // 22H2 / 23H2 形态
	Build         string // 22631.4317（BuildLabEx 优先，缺则 CurrentBuild）
	InstallDate   string
	Is64Bit       bool
	Uptime        string // 人类可读（天/时/分）
	UptimeSeconds int64  // 机器可读（前端轮询/排序用）
}

// CPUInfo 处理器档案（HARDWARE 注册表 + 逻辑处理器枚举）。
type CPUInfo struct {
	Name     string
	Vendor   string
	SpeedMHz int // 标称标频（registry ~MHz 为当前值，如实注明口径）
	Cores    int
	Logical  int
	Sockets  int
}

// MemoryInfo 内存容量与当前水位（GlobalMemoryStatusEx；"静态档案"里的
// 唯一实时项——容量是静态的，占用是快照值，前端按"快照"语义呈现）。
type MemoryInfo struct {
	TotalBytes     uint64
	AvailableBytes uint64
	LoadPercent    uint32
	CommitTotal    uint64
	CommitLimit    uint64
}

// GPUInfo 显卡（display 设备类注册表逐项：驱动视角的硬件档案）。
type GPUInfo struct {
	Desc          string
	Provider      string
	DriverVersion string
	DriverDate    string
}

// DisplayInfo 活动显示器（EnumDisplayDevices/Settings：分辨率与刷新率为
// 当前模式快照；EDID 品牌型号首版缺席，见包注释）。
type DisplayInfo struct {
	Name      string // \\.\DISPLAY1 形态
	Width     int32
	Height    int32
	RefreshHz int32
	ColorBits int32
	Primary   bool
}

// VolumeInfo 逻辑卷档案（盘符/类型/容量/文件系统/卷标）。
type VolumeInfo struct {
	Letter     string // "C:"
	Label      string
	FileSystem string
	Type       string // fixed / removable / network / cdrom
	TotalBytes uint64
	FreeBytes  uint64
}

// NetInfo 网络接口档案（标准库 net：MAC/状态/IP；不含网关与 DNS——
// 网络诊断归 lan/publicip 模块，本表只给"这台机器有什么"）。
type NetInfo struct {
	Name string

	MAC       string
	MTU       int
	Up        bool
	Loopback  bool
	Addresses []string
}

// Report 一次全量档案快照（各段独立降级：单段采集失败其余照常送达）。
type Report struct {
	Machine  MachineInfo
	OS       OSInfo
	CPU      CPUInfo
	Memory   MemoryInfo
	GPUs     []GPUInfo
	Displays []DisplayInfo
	Volumes  []VolumeInfo
	Network  []NetInfo
	Errors   []string // 段级采集告警（空=全量成功；有告警如实透出前端）
}
