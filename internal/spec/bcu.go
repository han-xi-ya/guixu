package spec

// 据旧家 bcu 模块（Go 与 Rust 两侧）实测：
// 自包含便携 ZIP 有两种命名；框架依赖 ZIP、安装器和 7z 不走这条装链。
// 根目录启动器会很快退出，有 win-x64 真身时应直接托管它；老布局回退根目录。
var bcu = Spec{
	ID:          "bcu",
	NameCN:      "BC 卸载工具",
	Description: "托管 Bulk Crap Uninstaller 便携版；软件卸载由用户在原版窗口内操作",
	Category:    "system",
	Aliases:     []string{"BCU", "Bulk Crap Uninstaller", "批量卸载"},
	Source:      Source{Kind: "Github", Owner: "BCUninstaller", Name: "Bulk-Crap-Uninstaller"},
	Asset: AssetRule{
		Kind: "zip", Pattern: "BCUninstaller_*_portable.zip",
		LegacyPattern: "BCUninstaller_*_portable-x64.zip",
	},
	Layout: Layout{
		TreePrefix: "bcu", Anchor: "BCUninstaller.exe", AnchorAtRoot: true,
		PreferredExeDir: "win-x64",
	},
	Process: ProcessRule{Exe: "BCUninstaller.exe", Mutex: `Global\BCU-singleinstance`, Messenger: "secondInstance"},
	Update:  UpdateRule{Channels: []string{"stable"}, RequireOfficialDigest: true},
	Quirks:  Quirks{Elevate: true, SingleInstanceGlobal: true, ExternalInstances: true},
}

func init() { mustRegister(bcu) }
