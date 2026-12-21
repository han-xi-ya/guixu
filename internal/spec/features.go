package spec

// 软件/功能标识单源。
//
// 命名门禁（红线 F7）要求引擎层、UI 层、装配层都不许把具体软件名写死在流程里。
// 装配层（cmd/guixu）把"某个内置功能页 / 某个包管理器软件"接到它的视图与命令上，
// 本质是一张 id→处理逻辑 的接线表；接线表引用的 id 必须是**数据**，不是散落的字面量。
// 于是这些 id 在这里以导出常量给出一份，装配层引用常量而非字符串本身。
//
// 内置功能页不是"托管软件"（不在 All() 里），但它们的 id 同样要单源，
// 否则搜索、导航、快捷轮盘各处各写一遍，改一处漏一处。

// 内置功能页 id（归墟自带、非托管软件）。
const (
	FeatureQuickwheel = "quickwheel" // 右键快捷轮盘设置页
	FeatureTaskbarTB  = "taskbartb"  // 任务栏透明（内置 TaskbarTB 启停，方案 C）
	FeatureNettest    = "nettest"    // TCP 连通性测试
	FeatureSpeedtest  = "speedtest"  // 测网速（固定测速端点的有界下载探测，主动出网；结果只含带宽数字）
	FeatureLan        = "lan"        // 局域网发现
	FeaturePublicIP   = "publicip"   // 公网 IP 查看
	FeatureWiFi       = "wifi"       // Wi-Fi 密码查看
	FeaturePortKill   = "portkill"   // 释放端口
	FeaturePortscan   = "portscan"   // 端口探测（对单个目标多端口主动 TCP 探测，属出网动作）
	FeatureSysInfo    = "sysinfo"    // 系统信息档案
	FeatureEnvCheck   = "envcheck"   // 开发环境检测
	FeatureAICLI      = "ai-cli"     // AI 命令行管理
	FeatureTerminal   = "terminal"   // Windows 内置终端
	FeatureWSL        = "wsl"        // WSL 子系统
	FeatureWechat     = "wechat"     // 微信 ClawBot（iLink 网关）
	FeatureFileshare  = "fileshare"  // 局域网快传（HTTP 传输站）
	FeatureJSON       = "json"       // JSON 格式化（本地处理，不联网）
	FeatureQRCode     = "qrcode"     // 二维码生成（本地渲染，不联网、不保存内容）
)

// WheelWindow 是轮盘/托盘的“打开归墟窗口”动作 id（不是功能页，也不在 spec.All() 里）。
const WheelWindow = "guixu-window"

// 非 spec.All() 登记、但装配层按 id 接线管理的软件 id。
// （已在 spec 登记的软件用 spec.Get 拿，不在此重复。）
const (
	PkgNanaZip    = "nanazip"    // Windows 应用包
	PkgEarTrumpet = "eartrumpet" // Windows 应用包 / 官方直装
	PkgDouzy      = "douzy"      // 安装包托管
	PkgRecordly   = "recordly"   // 安装包托管
)

// 上述包托管软件的显示名（同样单源在此，装配层不写死）。
const (
	PkgNanaZipTitle    = "NanaZip"
	PkgEarTrumpetTitle = "EarTrumpet"
)

// 装配层按 id 接线、且自身在 spec 登记的托管软件 id。
// 这里再给一份导出常量，只为让装配层的接线表引用常量而非字面量（单源仍在 spec 文件）。
const (
	AppFrpc         = "frpc"         // frpc 穿透控制台
	AppPiik         = "piik"         // Piik 屏幕分享服务控制台
	AppMotty        = "motty"        // Motty：数据走软件默认 %APPDATA%\motty；旧 junction 迁移用
	AppCCSwitch     = "ccswitch"     // CC Switch：主数据在 %USERPROFILE%\.cc-switch
	AppFlClash      = "flclash"      // FlClash：数据在 %APPDATA%\com.follow\clash
	AppPaseo        = "paseo"        // Paseo：守护数据在 %USERPROFILE%\.paseo
	AppAirsnip      = "airsnip"      // AirSnip 轻截：配置在 %APPDATA%\airsnip
	AppDbx          = "dbx"          // DBX：归墟改道主数据在 <root>\dbx
	AppArgus        = "argus"        // Argus 任务管理器
	AppArke         = "arke"         // Arke 文件管理器
	AppCrossdesk    = "crossdesk"    // CrossDesk 远程桌面
	AppEscrcpy      = "escrcpy"      // escrcpy 安卓投屏
	AppGoNavi       = "gonavi"       // GoNavi：配置在 %USERPROFILE%\.gonavi
	AppIPhoneMirror = "iphonemirror" // iPhoneMirror 苹果投屏
	AppKeyviz       = "keyviz"       // Keyviz 按键可视化
	AppMangoDisk    = "mangodisk"    // MangoDisk
	AppOpenIDEA     = "openidea"     // OpenIDEA：数据在 ai.l0ng.openidea
	AppZenLink      = "zenlink"      // ZenLink

	// 首启轮盘预设引用的其余托管软件 id（单源仍在各 spec 文件）。
	AppBcu       = "bcu"
	AppBili23    = "bili23"
	AppGuoheView = "guoheview"
	AppHEUKMS    = "heukms"
	AppPicLite   = "piclite"
	AppSniplite  = "sniplite"
)
