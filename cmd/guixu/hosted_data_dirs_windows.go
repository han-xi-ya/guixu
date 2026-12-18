package main

import (
	"strings"

	"guixu/internal/ledger"
	"guixu/internal/spec"
	product "guixu/internal/ui"
)

// dataDirDecl 是一家软件一个数据目录的声明：人话标签 + 路径模板（%VAR% 由 ResolveRoot 展开）。
type dataDirDecl struct{ label, template string }

// hostedDataDirTable：各家已声明的数据目录。放装配层——界面不认识具体软件；键用 spec 常量
// （红线：cmd 里不写软件名字面量）。模板里的目录名（com.ccswitch.desktop 等）不是精确软件名，
// 不触发判据。依据源码调研，主数据与界面缓存分开列。
var hostedDataDirTable = map[string][]dataDirDecl{
	spec.AppMotty: {
		{"程序数据", `%APPDATA%\motty`},
	},
	spec.AppCCSwitch: {
		{"主数据：主机与供应商配置", `%USERPROFILE%\.cc-switch`},
		{"界面与插件状态", `%APPDATA%\com.ccswitch.desktop`},
	},
	spec.AppFlClash: {
		{"订阅与内核配置", `%APPDATA%\com.follow\clash`},
		{"更新缓存", `%LOCALAPPDATA%\com.follow\clash\update`},
	},
	spec.AppPaseo: {
		{"守护进程数据：主机/项目/会话", `%USERPROFILE%\.paseo`},
		{"界面缓存（Electron userData）", `%APPDATA%\Paseo`},
	},
	spec.AppAirsnip: {
		{"配置", `%APPDATA%\airsnip`},
	},
}

// hostedDataDirsProvider 把声明的模板展开成绝对路径（解析失败的条目跳过）。
func hostedDataDirsProvider(id string) []product.HostedDataDir {
	decls, ok := hostedDataDirTable[id]
	if !ok {
		return nil
	}
	out := make([]product.HostedDataDir, 0, len(decls))
	for _, d := range decls {
		path, err := ledger.ResolveRoot(d.template)
		if err != nil {
			continue
		}
		out = append(out, product.HostedDataDir{Path: path, Label: d.label})
	}
	return out
}

// 各数据目录里条目的用途说明（rel 相对所属根、斜杠分隔）。未知条目留空（不硬凑）。
var mottyDataDesc = map[string]string{
	"icons":           "界面图标缓存",
	"logs":            "运行日志目录",
	"config.db":       "主机与连接配置（SQLite）",
	"config.db.bak":   "配置备份",
	"vault.json":      "凭据库：加密保存的主机口令 / 密钥",
	"vault.key":       "凭据库解密密钥",
	"known_hosts":     "SSH 受信主机指纹",
	"ai.db":           "AI 助手会话数据（SQLite）",
	"session-logs.db": "会话操作记录（SQLite）",
	"secrets-layout":  "凭据存储布局版本标记",
	"README.txt":      "归墟放置的数据目录说明",
	"logs/motty.log":  "主运行日志",
}

var ccswitchDataDesc = map[string]string{
	"cc-switch.db":       "主机与供应商配置数据库（SQLite）",
	"config.json":        "旧版配置（迁移后改名 .migrated）",
	"settings.json":      "应用设置",
	"logs":               "运行日志目录",
	"logs/cc-switch.log": "主运行日志",
	"app_paths.json":     "插件路径状态",
	".window-state.json": "窗口位置记忆",
	"EBWebView":          "WebView2 缓存",
}

var flclashDataDesc = map[string]string{
	"database.sqlite":         "订阅与配置记录（SQLite）",
	"config.yaml":             "生成给内核的总配置",
	"profiles":                "订阅配置集",
	"providers":               "规则 / 代理集缓存",
	"scripts":                 "自定义脚本（.js）",
	"mitm":                    "中间人模块与资源",
	"temp":                    "内核临时文件",
	"shared_preferences.json": "偏好设置",
	"GEOIP.metadb":            "GeoIP 库",
	"GEOSITE.dat":             "GeoSite 规则库",
	"ASN.mmdb":                "ASN 归属库",
	"FlClash.lock":            "单实例锁",
}

var paseoDataDesc = map[string]string{
	"config.json":      "守护进程配置",
	"paseo.db":         "编排数据（SQLite）",
	"agents":           "智能体定义",
	"projects":         "项目记录",
	"schedules":        "定时任务",
	"push-tokens.json": "推送令牌",
	"server-id":        "服务标识",
	"paseo.pid":        "运行进程 PID",
	"worktrees":        "工作树",
	"logs":             "日志目录",
	"Local Storage":    "界面本地存储",
	"Session Storage":  "界面会话存储",
	"Cache":            "界面缓存",
	"Code Cache":       "代码缓存",
	"GPUCache":         "GPU 缓存",
	"Preferences":      "Chromium 偏好",
	"Network":          "网络状态缓存",
}

var airsnipDataDesc = map[string]string{
	"config.toml": "截图工具配置",
}

// hostedDataDescribe 按 id 选表返回条目用途；Motty 崩溃日志给通用说明。
func hostedDataDescribe(id, rel string) string {
	var m map[string]string
	switch id {
	case spec.AppMotty:
		m = mottyDataDesc
	case spec.AppCCSwitch:
		m = ccswitchDataDesc
	case spec.AppFlClash:
		m = flclashDataDesc
	case spec.AppPaseo:
		m = paseoDataDesc
	case spec.AppAirsnip:
		m = airsnipDataDesc
	default:
		return ""
	}
	if d, ok := m[rel]; ok {
		return d
	}
	if id == spec.AppMotty && strings.HasPrefix(rel, "logs/crash-") {
		return "崩溃日志"
	}
	return ""
}
