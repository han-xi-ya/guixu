package main

import (
	"path/filepath"
	"strings"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/spec"
	product "guixu/internal/ui"
)

// dataDirDecl 是一家软件一个数据目录的声明：人话标签 + 路径模板。
// 模板支持 %VAR%（ResolveRoot 展开）与 %GUIXU_ROOT%（替换为归墟数据根）。
type dataDirDecl struct{ label, template string }

// hostedDataDirTable：各家已声明的数据目录。放装配层——界面不认识具体软件；键用 spec 常量
// （红线：cmd 里不写软件名字面量）。依据上游源码调研，主数据与界面/框架缓存分列。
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
	spec.AppDbx: {
		{"主数据（归墟改道）", `%GUIXU_ROOT%\dbx`},
		{"框架数据", `%APPDATA%\com.dbx.app`},
		{"诊断与 WebView2", `%LOCALAPPDATA%\com.dbx.app`},
	},
	spec.AppArgus: {
		{"设置", `%APPDATA%\dev.argus.taskmanager`},
		{"日志 / 历史 / 更新", `%LOCALAPPDATA%\dev.argus.taskmanager`},
	},
	spec.AppOpenIDEA: {
		{"配置与用户数据", `%APPDATA%\ai.l0ng.openidea`},
		{"缓存 / 索引 / 日志", `%LOCALAPPDATA%\ai.l0ng.openidea`},
	},
	spec.AppKeyviz: {
		{"设置（store.json）", `%APPDATA%\org.keyviz`},
		{"WebView2 缓存", `%LOCALAPPDATA%\org.keyviz`},
	},
	spec.AppZenLink: {
		{"界面偏好", `%APPDATA%\ZenLink-Next`},
		{"设备 / 密钥 / 日志 / adb", `%LOCALAPPDATA%\ZenLink-Next`},
	},
	spec.AppMangoDisk: {
		{"插件与窗口状态", `%APPDATA%\app.mangodisk.desktop`},
		{"数据 / 缓存 / 日志", `%LOCALAPPDATA%\app.mangodisk.desktop`},
	},
	spec.AppArke: {
		{"设置 / 受信主机", `%APPDATA%\Arke`},
		{"日志 / 索引 / 缩略图 / 更新", `%LOCALAPPDATA%\Arke`},
	},
	spec.AppGoNavi: {
		{"主机 / 密钥 / 审计 / 日志", `%USERPROFILE%\.gonavi`},
		{"WebView2 缓存", `%APPDATA%\GoNavi`},
	},
	spec.AppEscrcpy: {
		{"配置", `%APPDATA%\escrcpy`},
		{"更新缓存", `%LOCALAPPDATA%\escrcpy-updater`},
	},
	spec.AppCrossdesk: {
		{"配置 / 可信设备", `%APPDATA%\CrossDesk`},
		{"缓存 / 身份 / 密钥", `%LOCALAPPDATA%\CrossDesk`},
		{"无人值守服务", `%ProgramData%\CrossDeskUnattended`},
	},
	spec.AppIPhoneMirror: {
		{"设置 / 日志 / 模型", `%LOCALAPPDATA%\iPhoneMirror`},
		{"驱动包", `%LOCALAPPDATA%\iPhoneMirror.Driver`},
		{"驱动操作记录", `%ProgramData%\iPhoneMirror.Driver`},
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
		tmpl := strings.ReplaceAll(d.template, "%GUIXU_ROOT%", dataroot.Root())
		path, err := ledger.ResolveRoot(tmpl)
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
	"cc-switch.db-shm":   "SQLite 共享内存",
	"cc-switch.db-wal":   "SQLite 预写日志",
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
	"worktrees":        "工作树",
	"push-tokens.json": "推送令牌",
	"server-id":        "服务标识",
	"paseo.pid":        "运行进程 PID",
	"logs":             "日志目录",
	"Local Storage":    "界面本地存储",
	"Session Storage":  "界面会话存储",
	"Cache":            "界面缓存",
	"Code Cache":       "代码缓存",
	"GPUCache":         "GPU 缓存",
	"Preferences":      "Chromium 偏好",
	"Network":          "网络状态缓存",
}

var argusDataDesc = map[string]string{
	"settings.json": "应用设置",
	"logs":          "诊断日志目录",
	"history":       "使用历史",
	"updates":       "更新下载与待装记录",
}

var openideaDataDesc = map[string]string{
	"settings.toml":      "编辑器设置",
	"recent.json":        "最近项目",
	"languages":          "语言配置",
	"plugins":            "插件",
	"scratches":          "临时草稿",
	"history":            "本地历史",
	"project-trust.json": "项目信任记录",
	"tools":              "工具链",
	"index":              "代码索引",
	"cache":              "缓存",
	"lsp":                "语言服务器数据",
	"logs":               "日志目录",
}

var keyvizDataDesc = map[string]string{
	"store.json": "全部用户设置（含快捷键）",
	"EBWebView":  "WebView2 缓存",
}

var zenlinkDataDesc = map[string]string{
	"next-prefs.json":    "窗口/界面偏好",
	"settings.json":      "核心设置",
	"devices.json":       "设备列表",
	"secrets.json":       "凭据（DPAPI 加密）",
	"apple-devices.json": "苹果设备记录",
	"logs":               "运行日志目录",
	"platform-tools":     "下载的 adb 平台工具",
	"driver-kit":         "驱动套件",
	"native":             "内嵌原生库解包",
	"lang":               "语言包（.po）",
}

var mangoDiskDataDesc = map[string]string{
	"data":               "持久数据",
	"runtime":            "运行时状态",
	"cache":              "缓存",
	"logs":               "日志目录",
	".window-state.json": "窗口位置记忆",
}

var arkeDataDesc = map[string]string{
	"settings.json":  "文件管理器设置",
	"known_hosts":    "SFTP 受信主机键",
	"shelf.json":     "货架（临时收藏）",
	"arke.log":       "运行日志",
	"bin-usage":      "回收站记录",
	"index.bin":      "文件索引",
	"menu-icons.bin": "菜单图标缓存",
	"thumbs":         "缩略图缓存",
	"updates":        "更新缓存",
}

var goNaviDataDesc = map[string]string{
	"connections.json":   "主机连接配置",
	"daily_secrets.json": "每日密钥",
	"web_auth.json":      "Web 认证",
	"web_sessions.json":  "Web 会话",
	"gonavi.log":         "运行日志",
	"drivers":            "驱动",
	"storage_root.json":  "数据根引导",
}

var escrcpyDataDesc = map[string]string{
	"config.json": "escrcpy 配置（electron-store）",
	"logs":        "运行日志目录",
}

var crossdeskDataDesc = map[string]string{
	"trusted-devices":        "可信设备名单",
	"cache":                  "ID/密码缓存",
	"identity.json":          "本机身份",
	"server_identities.json": "自建身份（可登录密钥）",
	"config.ini":             "连接参数（码率等）",
}

var iphoneMirrorDataDesc = map[string]string{
	"Logs":               "运行日志目录",
	"Components":         "组件（GPU 插帧模型等）",
	"Packages":           "驱动包下载/暂存",
	"Operations":         "驱动操作日志",
	"Backups":            "驱动回滚快照",
	"virtual-camera.png": "虚拟摄像头待机图",
}

var airsnipDataDesc = map[string]string{
	"config.toml": "截图工具配置",
}

// hostedDataDescribe 按 id 选表返回条目用途；精确表未命中时按扩展名/目录名给通用简介，
// 保证每个目录、每个文件都有一句话说明（不硬凑，宁可通用也不留空）。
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
	case spec.AppArgus:
		m = argusDataDesc
	case spec.AppOpenIDEA:
		m = openideaDataDesc
	case spec.AppKeyviz:
		m = keyvizDataDesc
	case spec.AppZenLink:
		m = zenlinkDataDesc
	case spec.AppMangoDisk:
		m = mangoDiskDataDesc
	case spec.AppArke:
		m = arkeDataDesc
	case spec.AppGoNavi:
		m = goNaviDataDesc
	case spec.AppEscrcpy:
		m = escrcpyDataDesc
	case spec.AppCrossdesk:
		m = crossdeskDataDesc
	case spec.AppIPhoneMirror:
		m = iphoneMirrorDataDesc
	}
	if m != nil {
		if d, ok := m[rel]; ok {
			return d
		}
	}
	if id == spec.AppMotty && strings.HasPrefix(rel, "logs/crash-") {
		return "崩溃日志"
	}
	return genericDataDescribe(rel)
}

// dirHints：常见目录名 → 用途（无扩展名的条目多半是目录）。
var dirHints = map[string]string{
	"logs": "日志目录", "log": "日志目录", "cache": "缓存", "data": "数据目录", "config": "配置目录",
	"plugins": "插件", "plugin-data": "插件数据", "plugin-settings": "插件设置", "agents": "智能体定义",
	"agent-requests": "智能体请求", "projects": "项目记录", "schedules": "定时任务", "worktrees": "工作树",
	"history": "历史记录", "temp": "临时文件", "profiles": "订阅/配置集", "providers": "规则与代理集",
	"scripts": "脚本", "mitm": "中间人模块", "drivers": "驱动", "driver-kit": "驱动套件", "models": "模型",
	"backups": "备份", "icons": "图标", "native": "内嵌原生库", "lang": "语言包", "platform-tools": "adb 平台工具",
	"trusted-devices": "可信设备", "identity": "身份", "update": "更新缓存", "updates": "更新缓存",
	"bin-usage": "回收站记录", "thumbs": "缩略图缓存", "index": "索引", "lsp": "语言服务器数据",
	"tools": "工具链", "scratches": "临时草稿", "automations": "自动化", "consoles": "控制台", "mcp": "MCP 数据",
	"creations": "创作内容", "uploads": "上传内容", "loops": "循环任务", "desktop-attachments": "桌面附件",
	"paseo-attachments": "附件", "terminal-worker": "终端工作进程", "runtime": "运行时状态", "state": "状态",
	"sessions": "会话", "components": "组件", "packages": "驱动包", "operations": "驱动操作记录",
	"local storage": "界面本地存储", "session storage": "界面会话存储", "code cache": "代码缓存",
	"gpucache": "GPU 缓存", "ebwebview": "WebView2 缓存", "network": "网络状态缓存",
	"blob_storage": "临时二进制存储", "dictionaries": "词典", "shared dictionary": "共享词典",
	"gradle": "Gradle 构建缓存", "creation": "创作内容",
}

// genericDataDescribe 按目录名或扩展名推断用途，兜底让每条都有简介。
func genericDataDescribe(rel string) string {
	base := rel
	if i := strings.LastIndex(rel, "/"); i >= 0 {
		base = rel[i+1:]
	}
	lower := strings.ToLower(base)
	if d, ok := dirHints[lower]; ok {
		return d
	}
	if strings.Contains(lower, ".db-shm") {
		return "SQLite 共享内存"
	}
	if strings.Contains(lower, ".db-wal") {
		return "SQLite 预写日志"
	}
	if strings.Contains(lower, "crash") {
		return "崩溃日志 / 转储"
	}
	switch strings.ToLower(filepath.Ext(base)) {
	case ".db", ".sqlite", ".sqlite3":
		return "数据库文件（SQLite）"
	case ".json":
		return "配置 / 数据（JSON）"
	case ".toml":
		return "配置文件（TOML）"
	case ".yaml", ".yml":
		return "配置文件（YAML）"
	case ".ini", ".cfg":
		return "配置文件（INI）"
	case ".log":
		return "日志文件"
	case ".lock":
		return "锁 / 标记文件"
	case ".pid":
		return "运行进程号"
	case ".mmdb":
		return "GeoIP / 归属数据库"
	case ".dat", ".bin":
		return "二进制数据文件"
	case ".exe":
		return "可执行 / 更新包"
	case ".bak", ".old":
		return "备份文件"
	case ".js":
		return "脚本（JavaScript）"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico":
		return "图片"
	case ".css":
		return "样式表"
	case ".html":
		return "网页文件"
	case ".md":
		return "说明文档"
	case ".txt":
		return "文本说明"
	case ".key":
		return "密钥文件"
	case ".blockmap":
		return "更新差量索引"
	}
	if !strings.Contains(base, ".") {
		return "子目录"
	}
	return ""
}
