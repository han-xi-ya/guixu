// Package engine 是归墟的**引擎层**：七个引擎位的接口**一次定齐**。
//
// # 为什么是"一个包七个文件"，不是"七个子包"
//
// 三条理由，都是实测/判据逼出来的，不是口味：
//
//  1. **依赖方向判据按目录名精确匹配**。internal/gates 的 DependencyDirection
//     判据比较的是"文件所在目录"与"规则里的目录名"是否**完全相等**：
//     `internal/engine → internal/ui` 这条禁令，只在目录恰好叫 internal/engine 时才生效。
//     拆成 internal/engine/version 之类，这条禁令就**静默失效**了 ——
//     判据失效等于没写（红线 F7 的同族：白名单/白洞开大了，判据就成了摆设）。
//  2. 七个位共享同一份数据（spec.Spec）与同一套错误口径
//     （Slot 定位 + 各位失败时如实报错话），拆包只会把"这个错误是哪个位的"这类信息
//     搬进跨包的 import 里，纯增摩擦、不增约束。
//  3. **一位一文件仍然成立**：version.go / update.go / process.go / catalog.go /
//     install.go / uninstall.go —— 加一位 = 加一个文件，不改别人的文件。
//
// # 依赖方向
//
//	engine → spec      引擎读 spec 的数据做事；spec 是纯数据，不反向依赖引擎
//	engine ↛ ui        引擎不回头依赖 UI（判据：internal/gates 的依赖方向闸）
//	engine → platform  引擎**调用**平台层的 Win32 能力（msgwin / procexec / procinfo…）；
//	                   平台层是被调方，**绝不 import 引擎**（判据 dependency-direction 卡死）。
//	                   引擎里仍只写"通用做法 + 读 spec 数据"，不许出现任何软件名。
//
// # 七个位与本包的对应
//
//	| 位 | 文件        | 承载类型                          | 现状                       |
//	|---|---|-----------------------------------|----------------------------|
//	| 装 | host.go      | Installer（HostSlot）             | **已实现**：自己取数+校验+解包 |
//	| 卸 | uninstall.go | Uninstaller | 已实现：按版本计划、确认、隔离撤账 |
//	| 启停 | process.go | ProcessControl                    | 意图型接口，实现留平台层   |
//	| 唤窗 | process.go | WindowWake                        | 意图型接口 + 静态能力判定  |
//	| 版本 | version.go | Version                           | 引擎自带纯逻辑（归一/比较）|
//	| 更新 | update.go  | UpdateSource / UpdateResult       | 判定归引擎，取数留平台层   |
//	| 目录 | catalog.go | Catalog                           | **已实现**（归墟自己的落位）|
//
// # 三条纪律
//
//  1. **不许硬编码软件名** —— 差异只许在 internal/spec（见 engine_test.go 的自查判据）。
//  2. **更新检查的三种结果不许混**：不支持更新 / 没有更新 / 检查失败，各有各的出口。
//  3. **有意不做的位必须诚实报"未实现"**：不许假成功、不许返回 nil、不许返回空字符串。
//
// # 装与卸的现状
//
// 装法只许有一套，且就是归墟这一套（README 硬约束 2）——
// 下载、校验、解包、落位、记账全部自己实现，不遥控任何外部工具。
//
// 于是本层现状如下，**每段都要诚实标到位**：
//
//	装（host.go）    自己从上游取数 → 校验官方摘要 → 解包 → 落位 → 记账  **已实现**
//	落位（catalog.go + dataroot） <own>/versions/<id>/<version>/         **已实现**（判据 own-layout 卡）
//	导入（adopt）     盘上已有副本 → 复核 → 搬进来  **已实现，机主点名才用**（运行时不依赖它）
//	卸（uninstall.go）只在确认目标、排除进程占用后撤下该版
//	启停 / 唤窗（process.go）  实现落平台层  **未接线**
package engine

// Slot 是七个引擎位之一。
//
// 位是"接口的槽位"，不是"功能清单"：位齐了，加一家软件只填数据、不改引擎
// （旧家的病根不是某门语言，是**引擎位不齐**）。
type Slot string

const (
	// SlotInstall 是"装"位。
	SlotInstall Slot = "install"
	// SlotUninstall 是"卸"位。
	SlotUninstall Slot = "uninstall"
	// SlotProcess 是"启停"位（含探活）。
	SlotProcess Slot = "process"
	// SlotWake 是"唤窗"位。
	SlotWake Slot = "wake"
	// SlotVersion 是"版本"位。
	SlotVersion Slot = "version"
	// SlotUpdate 是"更新"位。
	SlotUpdate Slot = "update"
	// SlotCatalog 是"目录"位。
	SlotCatalog Slot = "catalog"
)

// Slots 是七个位的清单，**顺序即文档顺序**。
//
// 判据：engine_test.go 的 TestSlotInventory 会核这份清单与 SlotOwners 一一对应，
// 不许出现"清单上写着有、代码里没有"的空位。
var Slots = []Slot{
	SlotInstall,
	SlotUninstall,
	SlotProcess,
	SlotWake,
	SlotVersion,
	SlotUpdate,
	SlotCatalog,
}

// SlotOwners 记每一位由哪个导出类型承载（判据用：七个位不许有空位）。
//
// 用**类型**而不是函数：位是接口的槽位，接口的形状比某个具体实现更要紧。
var SlotOwners = map[Slot]any{
	SlotInstall:   (*Installer)(nil),
	SlotUninstall: (*Uninstaller)(nil),
	SlotProcess:   (*ProcessControl)(nil),
	SlotWake:      (*WindowWake)(nil),
	SlotVersion:   (*Version)(nil),
	SlotUpdate:    (*UpdateSource)(nil),
	SlotCatalog:   (*Catalog)(nil),
}
