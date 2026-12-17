// Package spec 是归墟的**差异面**所在：一家软件 = 一份数据声明。
//
// 核心设计：**差异面从代码里抽成数据** —— 引擎只写一次，模块只填数据。
// 这条是从旧家现场学来的：真正值钱的从来不是某门语言的分层，而是这一抽。
//
// 要避开的坑：把「这家的 exe 叫什么、装哪、怎么唤窗」写成每家一份逻辑
// （旧家一个模块近 5,000 行），于是加一家 = 再写一遍同样的流程。
//
// **三条硬规矩**（由 `spec_test.go` 的判据机械保证，不是文档里的一句话）：
//
//  1. 本包之外不许出现具体软件名（差异只许在这里）；
//  2. 逻辑只许在 `internal/engine`，本包只放数据；
//  3. 每个软件的「方言行数」有上限，超限即红（旧实现dialect 闸的 Go 侧对应物）。
package spec

// Source 是上游软件的发布来源。
type Source struct {
	// Kind 取值 Github / Site / Direct。
	Kind string `json:"kind"`
	// Owner 与 Name 用于 Kind=GitHub。
	Owner string `json:"owner,omitempty"`
	Name  string `json:"name,omitempty"`
	// FeedURL 用于 Kind=Site 或 Direct。
	FeedURL string `json:"feedUrl,omitempty"`
}

// RepositoryURL 把 GitHub 源的 Owner/Name 拼成完整仓库地址。spec 是纯数据包，
// 这里只许无控制流的拼接：非 Github 源不得调它（调用方按 Kind=="Github" 把关）。
// 界面判据（ui-numeric-single-source）禁在 internal/ui 拼地址，唯一拼法放数据层。
func (s Source) RepositoryURL() string {
	return "https://github.com/" + s.Owner + "/" + s.Name
}

// AssetRule 说清"这一家上游发的是什么形状的包"。
type AssetRule struct {
	// Pattern 匹配资产文件名；* 是通配符，{version} 是发布标签归一后的版本。
	Pattern string `json:"pattern"`
	// LegacyPattern 仅在主匹配式没有命中时用于识别旧版资产。
	LegacyPattern string `json:"legacyPattern,omitempty"`
	// Kind 取值 zip / bareExe / msi / rar / msix / nsis / rar5（msi、rar 走系统工具解出落位；其余无实证不实现）。
	Kind string `json:"kind"`
	// DotNetDesktopPattern is the smaller amd64 package for machines with the required desktop runtime.
	DotNetDesktopPattern string `json:"dotNetDesktopPattern,omitempty"`
	DotNetDesktopMajor   int    `json:"dotNetDesktopMajor,omitempty"`
}

type PackageVariant string

const (
	PackageSlim       PackageVariant = "slim"
	PackageStandalone PackageVariant = "standalone"
)

// PackageChoice is a verified release asset offered for installation or a same-version switch.
type PackageChoice struct {
	Variant     PackageVariant
	Label       string
	SizeText    string
	BlockedNote string
}

// Layout 说清"装到哪儿、靠什么认"。
type Layout struct {
	// TreePrefix 是安装目录前缀，如 "openidea_"；空表示无前缀。
	TreePrefix string `json:"treePrefix,omitempty"`
	// Anchor 是落位锚点，如 "airsnip.exe"。
	Anchor string `json:"anchor"`
	// Required 是必须同时存在的文件（空 = 只认 anchor）。
	Required []string `json:"required,omitempty"`
	// AnchorAtRoot 表示锚点必须在根目录（false = 允许单层包装目录）。
	AnchorAtRoot bool `json:"anchorAtRoot,omitempty"`
	// PreferredExeDir 是启动器旁的子目录；其中有同名真身时，启动与摘要都认内层。
	PreferredExeDir string `json:"preferredExeDir,omitempty"`
}

// ProcessRule 说清"怎么起、怎么找、怎么唤"。
type ProcessRule struct {
	// QuitPipe 是优雅退出的管道名；{sid} 表示替换为当前用户 SID。
	QuitPipe     string  `json:"quitPipe,omitempty"`
	QuitPipeLine string  `json:"quitPipeLine,omitempty"`
	ResetHotkey  uintptr `json:"resetHotkey,omitempty"`
	// Exe 是相对安装目录的可执行文件名。
	Exe string `json:"exe"`
	// Args 是启动参数。
	Args []string `json:"args,omitempty"`
	// WindowClass 是唤窗用的窗口类名。
	WindowClass string `json:"windowClass,omitempty"`
	// WindowTitleLike 是唤窗用的标题匹配。
	WindowTitleLike string `json:"windowTitleLike,omitempty"`
	// Mutex 是单实例互斥名。
	Mutex string `json:"mutex,omitempty"`
	// Messenger 是命令投递方式：wmCommand / copydata / pipe / none。
	Messenger string `json:"messenger,omitempty"`
	// DataRelocate 是数据目录改道位置；空 = 用软件自己的默认。
	DataRelocate string `json:"dataRelocate,omitempty"`
	// SessionOwned requires the launching controller to retain the child and its control channel.
	SessionOwned bool `json:"sessionOwned,omitempty"`
	// Headless 表示**这家没有常驻进程形态**：它的 exe 跑完即退（CLI）或由智能体
	// 按需挂为子进程（MCP），归墟"启动/停止/唤窗"对它都不成立。
	// 实证：sculta.exe 无参打印用法即退，点"启动当前版"必然起不来。
	// 置位后引擎 Start 直接拒（如实报错，不空跑），进程面板不画启动钮。
	Headless bool `json:"headless,omitempty"`
}

// UpdateRule 说清"怎么查更新"。
type UpdateRule struct {
	// TagGlob 限定可安装的发布标签；空表示不额外过滤。
	TagGlob string `json:"tagGlob,omitempty"`
	// Channels 是发布通道，如 ["stable"] 或 ["stable", "beta"]。
	Channels []string `json:"channels"`
	// RequireOfficialDigest 表示必须有官方摘要才允许安装（红线：无摘要不装）。
	RequireOfficialDigest bool `json:"requireOfficialDigest"`
}

// Quirks 是行为怪癖位。
//
// 这些不是"好听的分类"，是**引擎必须据此改变行为的实证事实**：
// 填错一位，引擎就会在真机上一个具体动作上失败（740 直拒、外部实例被误杀等）。
type Quirks struct {
	// Elevate 表示需要提权运行。
	// 实证：旧实现internal/modules/airsnip/instance/commands_windows.go:33
	// 的 errorElevationRequired = 740，未提权父进程 CreateProcess 直接失败。
	Elevate bool `json:"elevate,omitempty"`
	// SingleInstanceGlobal 表示单实例锁是全局命名空间。
	SingleInstanceGlobal bool `json:"singleInstanceGlobal,omitempty"`
	// DataRelocate 表示软件会把数据目录改道。
	DataRelocate bool `json:"dataRelocate,omitempty"`
	// MSIX 表示是包渠道形态。
	MSIX bool `json:"msix,omitempty"`

	// SelfUpdateConflicts 表示**上游自带更新会与托管版本树打架**。
	//
	// 实证（旧实现internal/modules/airsnip/instance/config.go:13-31）：
	// 上游自更新会原地覆盖当前 exe 并重启，替换掉托管目录里的文件；
	// 因此每次托管启动前必须就地改写 config.toml 的 auto_check_update=false。
	// 不标记这一位，引擎就会让"版本库说 0.14.0、磁盘上的 exe 已被换成 1.1.1"
	// 这种账实漂移静默发生（红线 B5）。
	SelfUpdateConflicts bool `json:"selfUpdateConflicts,omitempty"`

	// ExternalInstances 表示**外部起的实例也能接手工作**。
	//
	// 实证（旧实现internal/modules/airsnip/module.go:15-17 与旧家规格 的
	// SINGLE_INSTANCE_GLOBAL 注）：第二实例 ≤500ms 向第一实例交接后自灭，
	// 不管第一实例是谁起的。⇒ 引擎只能"唤"，不能"杀"：那个进程可能是
	// 机主自己双击起的，杀了就是替他做决定（红线 A4 强杀确认）。
	ExternalInstances bool `json:"externalInstances,omitempty"`

	// SingleFileImport 表示便携形态是**单个可执行文件**（旁边可带一份配置文件），
	// 本机导入时按文件挑选、版本可从文件名/文件属性识别，而不是选整个目录。
	// 实证：rufus 的便携单 exe + 随行 rufus.ini。导入实现仍按具体软件分派，
	// 界面与迁移层只读这一位决定交互形状，不硬编码软件名（红线 F7）。
	SingleFileImport bool `json:"singleFileImport,omitempty"`

	// PortableProfileDir 表示托管启动要把软件的可移植配置目录指到
	// **版本目录之外**的 `根/<ID>`（各家共用一份配置），且切版本/卸载前
	// 必须核对版本目录里没有随行数据，防止数据被版本树吞掉。
	// 引擎只读这一位决定启动形状与数据核对，不硬编码软件名（红线 F7）。
	PortableProfileDir bool `json:"portableProfileDir,omitempty"`

	// SharedProfile redirects this portable sibling to data/<ID> without changing portable mode.
	SharedProfile string `json:"sharedProfile,omitempty"`

	// PreserveVersionData protects files beside a portable single-file app from version cleanup.
	PreserveVersionData bool `json:"preserveVersionData,omitempty"`

	// MD5OnlyDigest 表示**官方发布清单只给 MD5，从不给 SHA-256**。
	//
	// 实证（机主 2026-12-16 裁定）：果核看图官网清单三个资产全只有 md5 字段
	// （实测 3.6.0.141-便携版.zip）——摘要闸若一律只认 SHA-256，这家整页
	// "不可装"。置位后引擎接受按官方 MD5 校验下载，落账时补记**实测**的
	// SHA-256（红线"无官方摘要不装"不破：照校官方值，只是弱一档；
	// install-receipt 的 64 位摘要照有）。只适用于压缩包装形态，
	// bareExe 家不适用（单文件形态官方摘要就是文件本身，弱一档等于没闸）。
	MD5OnlyDigest bool `json:"md5OnlyDigest,omitempty"`
}

// Action 是"这一家能对外提供的一个动作"（如截图、打开设置面板）。
//
// 形状照旧实现`airsnip/mod.rs` 的 `commands.table`（D25 起是执行面的数据源）：
// 命令号、复探类名、要不要聚焦**全是数据**，引擎不认识任何具体命令号。
//
// 关键纪律：**PostMessage 返回成功 ≠ 动作生效**。所以有 ProofClass 的动作
// 必须给出复探类名，执行面以"那个窗出现了"为送达判据（红线 A2）。
// 没有独立窗可对账的动作 ProofClass 留空 —— 那是"尽力投递"，不许谎报成功。
type Action struct {
	// Verb 是动作标识（shot / settings 等），引擎按它查表。
	Verb string `json:"verb"`
	// Label 是界面按钮文字（表现层数据，界面不自己编）。
	Label string `json:"label"`
	// CommandID 是投递到隐藏消息窗的 WM_COMMAND wParam（WM_COMMAND 型动作）。
	CommandID uint32 `json:"commandId"`
	// LaunchArgs 非空 ⇒ 这个动作靠"带这些参数启动本家 exe"完成（命令行型），
	// 而不是往消息窗投 WM_COMMAND。实证：sniplite 的 daemon 不收 WM_COMMAND，
	// 只认 `sniplite capture`（该命令自带冷启动——没在跑就先拉起来再转发）。
	// 与 CommandID 二选一；填了 LaunchArgs 就忽略 CommandID。
	LaunchArgs []string `json:"launchArgs,omitempty"`
	// ProofClass 是"动作真的生效"的外部判据类名；空 = 无窗可对账，只能尽力投递。
	ProofClass string `json:"proofClass,omitempty"`
	// FocusProof 表示送达后把复探到的窗唤到前台（只对 settings 这类有可聚焦窗的动作有意义）。
	FocusProof bool `json:"focusProof,omitempty"`
}

// MCPRule 是"这一家自带 MCP 服务"的数据声明（差异面，引擎不认识具体软件）。
type MCPRule struct {
	// Exe 是 MCP 服务可执行文件相对安装目录的名字（如 sculta-mcp.exe）。
	Exe string `json:"exe"`
	// Name 是写进客户端 mcpServers 的键名（如 sculta）。
	Name string `json:"name"`
	// Args 是启动参数（stdio MCP 服务通常为空）。
	Args []string `json:"args,omitempty"`
	// HostScoped limits OMP registration to one host selected from the read-only catalog.
	HostScoped bool `json:"hostScoped,omitempty"`
	// UnsetProfileEnv keeps an inherited override from bypassing the portable profile.
	UnsetProfileEnv string `json:"unsetProfileEnv,omitempty"`
}

// Spec 是**一家软件的全部差异面**。
//
// 这就是旧家规格 的 Go 对应物：纯数据，无逻辑。
// 引擎（internal/engine）读这份数据做事；模块不写流程，只写数据。
type Spec struct {
	// ID 是软件标识，全局唯一，也是账本里的键。
	ID string `json:"id"`
	// NameCN 是中文名。
	NameCN string `json:"nameCn"`
	// Description 是一句话功能说明（裁剪口径见 docs/地基形状.md）。
	Description string `json:"description"`
	// Category 是分类：efficiency / desktop / network / developer / system / media。
	Category string `json:"category"`
	// Aliases 是搜索别名（拼音/英文/缩写）。
	Aliases []string `json:"aliases,omitempty"`
	// Hidden 表示默认隐藏但搜索可达（红线 A9）。
	Hidden bool `json:"hidden,omitempty"`

	// Source 是上游来源。
	Source Source `json:"source"`
	// Asset 是资产规则。
	Asset AssetRule `json:"asset"`
	// Layout 是落位布局。
	Layout Layout `json:"layout"`
	// Process 是进程规则。
	Process ProcessRule `json:"process"`
	// Update 是更新规则。
	Update UpdateRule `json:"update"`
	// Quirks 是怪癖位。
	Quirks Quirks `json:"quirks"`
	// Actions 是本家声明给界面的动作清单。
	// 空 = 这家没有可编程动作（界面不画任何按钮）。
	Actions []Action `json:"actions,omitempty"`
	// MCP 声明"这家自带 MCP 服务形态"：界面据此在托管页给出"一键接入 agent"，
	// 装配层把落位里的 Exe 写进各 AI 客户端的 mcpServers（键名 Name，参数 Args）。
	// 空 = 这家没有 MCP 形态（绝大多数），界面不画接入卡。
	MCP *MCPRule `json:"mcp,omitempty"`
	// QuickVerb 指定"轮盘/托盘点这一家 = 直接触发哪个动作"（如截图），
	// 实例不在场时先冷启动再触发。空 = 点击=启动（原行为）。
	// 实证：机主要求截图软件全程不碰键盘——"启动"与"截图"二选一时，
	// 截图（含顺手拉起）完全覆盖启动，单独的启动条目没有意义。
	QuickVerb string `json:"quickVerb,omitempty"`
}

// CatalogEntry 是目录条目：**首页列表、搜索、导航元数据的单源**。
//
// 对应旧实现的 `registry.rs::CatalogEntry`。
type CatalogEntry struct {
	ID          string
	NameCN      string
	Category    string
	Aliases     []string
	Hidden      bool
	Description string
}
