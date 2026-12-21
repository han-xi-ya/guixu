package systemtool

import (
	"iter"
	"slices"
	"strings"
)

const (
	GroupLabel     = "Windows 系统工具"
	shortcutPrefix = "system:"
)

// 工具 id 单源：轮盘预设等按 id 引用，不写第二份键。
const (
	HostsID    = "hosts"
	NetworkID  = "network"
	EnvID      = "env"
	ControlID  = "control"
	RegeditID  = "regedit"
	FirewallID = "firewall"
	CompMgmtID = "compmgmt"
)

// Tool describes a Windows entry point shown in Settings and shortcut pickers.
type Tool struct{ ID, Name, Detail, Action string }

var catalog = [...]Tool{
	{HostsID, "系统 hosts 文件", "域名映射 · System32\\drivers\\etc\\hosts", "用记事本打开"},
	{NetworkID, "网络适配器管理", "ncpa.cpl · 查看网络连接", "打开网络连接"},
	{EnvID, "系统环境变量", "查看或编辑 Path 与用户、系统变量", "打开环境变量"},
	{ControlID, "控制面板", "Windows 经典控制面板主页", "打开控制面板"},
	{RegeditID, "注册表编辑器", "可能需要管理员确认；修改前建议导出目标项", "打开注册表"},
	{FirewallID, "Windows 防火墙", "防火墙放行规则与通知配置", "打开防火墙"},
	{CompMgmtID, "计算机管理", "可能需要管理员确认；查看服务、设备和磁盘", "打开计算机管理"},
}

func Catalog() iter.Seq[Tool] { return slices.Values(catalog[:]) }

// Lookup 按工具 id 取目录项；找不到返回 false。
func Lookup(id string) (Tool, bool) {
	for _, t := range catalog {
		if t.ID == id {
			return t, true
		}
	}
	return Tool{}, false
}

// ShortcutID keeps system tools distinct from similarly named Guixu features.
func (t Tool) ShortcutID() string { return shortcutPrefix + t.ID }

func IsShortcut(id string) bool { return strings.HasPrefix(id, shortcutPrefix) }
