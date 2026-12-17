//go:build windows

package quickwheel

import "guixu/internal/systemtool"

// Windows' built-in symbol face keeps these silhouettes legible at small sizes.
func wheelGlyph(item Item) uint16 {
	if len(item.Children) != 0 {
		return 0xE8B7 // folder
	}
	switch item.Feature {
	case "settings":
		return 0xE713
	case "network", "publicip":
		return 0xE774
	case "wifi":
		return 0xE701
	case "lan", "subnetdesk":
		return 0xE968
	case "portscan":
		return 0xE721
	case "portkill":
		return 0xE711
	case "clipboard":
		return 0xE77F
	case "memo":
		return 0xE70B
	case "sysinfo":
		return 0xE770
	case "envcheck":
		return 0xE9D9
	case "wsl", "windterm", "termora", "omp":
		return 0xE756
	case "quickwheel", "quickmenu":
		return 0xE7B5
	case "airsnip":
		return 0xE8C8
	case "flclash", "frpc":
		return 0xE71B
	case "everything", "quicklook":
		return 0xE773
	case "piclite", "guoheview":
		return 0xEB9F
	case "nanazip":
		return 0xE7B8
	case "keyviz":
		return 0xE765
	case "eartrumpet":
		return 0xE767
	case "rammap", "litemonitor":
		return 0xE9D9
	case "recordly":
		return 0xE714
	case "papertodo":
		return 0xE73E
	case "sshkeys", "heukms":
		return 0xE8D7
	case "rufus", "mangodisk":
		return 0xEDA2
	case "crossdesk", "rustdesk":
		return 0xE83A
	case "speedtest":
		return 0xEC4A // 速度表
	case "fileshare":
		return 0xE898 // 共享
	case "wechat":
		return 0xE8BD // 聊天
	case "taskbartb":
		return 0xE7F4 // 任务栏
	}
	if systemtool.IsShortcut(item.Feature) {
		return 0xE713 // Windows settings
	}
	if item.Feature == "" {
		return 0xECAA
	} // application without a shell icon
	return 0xE74C // registered feature without a dedicated pictogram
}
