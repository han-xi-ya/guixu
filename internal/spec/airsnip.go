package spec

// 这是归墟的**第一份 Spec**。
//
// 写法纪律：**只填数据，不写流程**。
// 每个字段后面标的是**实测出处**，不是"大概如此"的印象：
// 参考旧家 Go 侧代码与 Rust 侧规格（只读结论，不搬逻辑）。
//
// 两家说法不一致的地方**不抹平**，在这里写明取谁、为什么 ——
// 快照会过期，取舍的理由不会。

// airsnip 是 AirSnip 轻截的全部差异面。
var airsnip = Spec{
	ID:     "airsnip",
	NameCN: "AirSnip 轻截",
	// 关于中文名：旧实现internal/app/catalog.go:20 写「AirSnip 轻截」，
	// 旧实现crates/bg-modules/src/airsnip/spec.rs 的 name_cn 写「AirSnip 截图」。
	// 取 旧实现的：快捷方式名也是「AirSnip 轻截」（service.go:682），
	// 说明这是产品自己的中文名，旧实现那个是它自起的显示名。
	// 另一个收进 Aliases，搜索仍能命中。
	Description: "轻量截图标注工具：托管版本、进程启停与截图/设置命令通道（需管理员运行）",
	// 描述取自 旧实现internal/app/catalog.go:21 的一长句，按旧实现D42 的
	// 「裁一句话」口径收短；分类沿用该文件的 Category: "desktop"（:22）。
	Category: "desktop",
	Aliases: []string{
		"AirSnip 截图", // 旧实现的显示名，收作搜索别名
		"轻截",
		"截图",
	},

	Source: Source{
		Kind:  "Github",
		Owner: "bd-dxg",
		Name:  "airsnip",
		// 实证：旧实现internal/modules/airsnip/service_test.go:406-407
		// 钉死 RepositoryURL() == "https://github.com/bd-dxg/airsnip"；
		// 旧家规格 也是 Source::Github { owner: "bd-dxg", name: "airsnip" }。
		// 两家独立给出同一个地址，这条没有分歧。
	},

	Asset: AssetRule{
		Pattern:       "airsnip-*-win-x64.zip",
		LegacyPattern: "jietu-v*-win-x64.zip", // v0.3.0–v0.5.0 的发布资产使用旧名。
		Kind:          "zip",
		// 实证：旧家规格 的 asset 注释「同 Release 并挂 zip/裸exe/latest.json:
		// 后缀闸只认 zip（裸 exe 会把"待解压包"当产物）」；
		// 旧实现module.go:7「从 GitHub Releases 下载 win-x64 便携 zip」。
		// 这条是**后缀闸**：同一 Release 挂着多种资产，只认这一档。
	},

	Layout: Layout{
		TreePrefix:   "airsnip",
		Anchor:       "airsnip.exe",
		AnchorAtRoot: false,
		// TreePrefix 的语义澄清（第一份 spec 撞出来的地基歧义）：
		// 归墟这个字段指**版本目录前缀** —— 旧实现实测目录是 airsnip_0.14.0。
		// 旧家规格 的 tree_prefix 指"包内包装层"，它写空是因为真包平铺，
		// 两者不是同一个东西，不能拿旧实现的空值覆盖 旧实现的目录事实。
		//
		// AnchorAtRoot=false：旧家规格 引 旧实现version/manager.go:382
		// 「必须位于根目录或单层包装目录」⇒ 不是恒在根的硬判据。
		// Required 留空：旧实现version/manager.go 只按锚点定位，不拒装；
		// 旧家规格 也留空，并注「真要多件自检须先按上游真实包中央目录实测
		// （事故 #146）」—— 没有实证就不加判据，这是红线 A2 的正面用法。
	},

	Process: ProcessRule{
		Exe:             "airsnip.exe",
		WindowClass:     "airsnip.hidden",
		Messenger:       "wmCommand",
		DataRelocate:    `%APPDATA%\airsnip\config.toml`,
		WindowTitleLike: "",
		// 无主窗 + 无 CLI + 上游自己的唤窗通道是死代码
		// （旧实现module.go:11-14）。控制面走上游托盘命令 ID 的
		// PostMessage WM_COMMAND，「投递即返回、以状态复探为准」（service.go:39-41）。
		//
		// WindowClass 取旧家规格 的 "airsnip.hidden"：它注「常驻隐藏消息窗
		// (标题 AirSnip, dwStyle=0 不可见)= 命令投递唯一目标类名」。
		// 旧家规格 的 mutex=None：单实例靠进程名快照，OpenMutex 无实证
		// （旧实现弃用，同口径）—— 所以这里也留空，不写一个没验过的互斥名。
		//
		// DataRelocate 填的是**配置文件位置**（旧实现service.go:42
		// 「配置不随 exe 目录 → 启动前就地接管 auto_check_update 单键」）。
		// 与 Quirks.DataRelocate 不是一回事：后者问"引擎要不要改道数据目录"，
		// airsnip 不需要改道，只需要知道去哪儿压那个键。
	},

	Update: UpdateRule{
		Channels:              []string{"stable"},
		RequireOfficialDigest: true,
		// 两家的口径分歧，取严：
		//   旧实现module.go:7「官方 digest 四层校验，内核 artifact 链收口」—— 实证有；
		//   旧家规格 写 require_official_digest=false，但那是 2026-12-06
		//   列表层两道闸的**默认档**（「形状不收紧、摘要降级展示不剔」），
		//   说的是"不在列表阶段剔掉没摘要的包"，不是"安装时不校验"。
		// 归墟的字段名是"必须有官方摘要才允许安装"（spec.go:70），
		// 按这个语义只能取 true —— 把默认档读成"不校验"会丢掉 旧实现实证的安全线。
	},

	Quirks: Quirks{
		Elevate:              true,
		SingleInstanceGlobal: true,
		SelfUpdateConflicts:  true,
		ExternalInstances:    true,
		// 四条全有实证：
		//   Elevate              旧实现commands_windows.go:33（740 直拒）
		//   SingleInstanceGlobal 旧家规格「第二实例 ≤500ms 交接后自灭」
		//   SelfUpdateConflicts  旧实现instance/config.go:13-31（原地覆盖）
		//   ExternalInstances    同上「不管第一实例是谁起的」
		// 旧家规格 的 quirks 是 ELEVATE | EXTERNAL_INSTANCES |
		// SINGLE_INSTANCE_GLOBAL，前三条与它一致；SelfUpdateConflicts 是
		// 旧实现独有的实证，旧实现没记 ⇒ 补上，不因为旧实现没写就丢掉。
		//
		// DataRelocate / MSIX 留 false：见 Process.DataRelocate 的说明；
		// 这不是 MSIX 渠道形态（是便携 zip）。
	},

	// 动作台账：照旧实现`commands.table` 的形状，只声明**界面真出钮**的两个。
	//
	// 命令号出处：旧实现instance/commands_windows.go:42-44 的 CmdShot=40001 /
	// CmdPin=40002 / CmdSettings=40003（上游 src/app/mod.rs 的 IDM_*，
	// 与托盘菜单一一对应）。旧实现instance_test.go:326 钉死了这三个数。
	// 复探类名出处：同文件 :51-58 的 WindowClassOverlay/WindowClassSettings
	// ——「投 40001 后 airsnip.overlay 必须出现、投 40003 后 airsnip.settings 必须出现」。
	//
	// **贴图（40002）按旧实现D28 不进声明面**：机主原话「不要贴图按钮」。
	// 这是"声明面收、能力面留"——命令号仍是上游事实，留在注释里，
	// 哪天机主改主意，加一条数据即可，不用改引擎（这也正是旧实现D28 的做法）。
	// 它不进 Actions 的另一个理由：剪贴板无位图时上游本就不建 airsnip.pin，
	// 没有外部判据可证送达，画成"点了成功"就是谎报（红线 A2）。
	Actions: []Action{
		{
			Verb:       "shot",
			Label:      "截图",
			CommandID:  40001,
			ProofClass: "airsnip.overlay",
		},
		{
			Verb:       "settings",
			Label:      "打开设置面板",
			CommandID:  40003,
			ProofClass: "airsnip.settings",
			// 旧实现service.go:509「focused 仅对 settings 有意义：
			// 截图/贴图本就没有可聚焦主窗概念」——只给 settings 聚焦。
			FocusProof: true,
		},
	},

	// 轮盘/托盘点击 = 直接截图（投 40001），不再"先启动"：
	// 截图条目已覆盖启动（不在场时引擎先冷启动再投递）。
	QuickVerb: "shot",
}

// init 把这份 spec 登记到目录单源。
//
// 没有控制流（判据 2 要求）：登记是"放进表里"，不是"做决策"。
func init() { mustRegister(airsnip) }
