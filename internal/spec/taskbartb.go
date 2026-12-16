package spec

// 内置 TaskbarTB 的落位登记（机主 2026-12-16 裁定：释放位进落位树）。
//
// 它不是托管软件——字节 go:embed 随归墟产物走，永不走下载/更新链，
// 所以 Source.Kind 用 "Embedded"（取数与更新引擎对它一律 Unsupported）。
// 登记进 registry 只为让落位树 `versions/taskbartb/<版本>/` 满足
// own-layout（每家有 spec）与 own-ledger-truth（盘上有目录账里就得有）
// 两条判据；Hidden 位保证它不上导航、不上软件管理表、不进轮盘，
// 界面口径与"内置功能页"完全一致（红线 A9）。
func init() {
	mustRegister(Spec{
		ID:          "taskbartb",
		NameCN:      "TaskbarTB 任务栏透明",
		Description: "内置任务栏透明工具：字节随归墟产物嵌入，释放到落位树后按路径托管启停；操作面在「任务栏透明」专属页。",
		Category:    "desktop",
		Hidden:      true,
		Source:      Source{Kind: "Embedded"},
		Asset:       AssetRule{Kind: "embedded", Pattern: "TaskbarTB.exe"},
		Layout:      Layout{Anchor: "TaskbarTB.exe", AnchorAtRoot: true},
		Process:     ProcessRule{Exe: "TaskbarTB.exe"},
		Update:      UpdateRule{Channels: []string{"stable"}, RequireOfficialDigest: false},
	})
}
