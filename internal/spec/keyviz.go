package spec

func init() {
	s := GitHubPortable{
		ID: "keyviz", NameCN: "Keyviz", Category: "desktop",
		Description: "在屏幕上显示按键。上游 2.1.x Windows 只发 MSI——归墟用 msiexec 管理安装（/a）把载荷解成便携落位（实测 2.1.2 的载荷就一个自带运行库的 keyviz.exe，解出即活，不碰系统注册表）；2.0.0a3 时代的便携 ZIP 走旧匹配式照样能装。",
		Aliases:     []string{"按键显示", "键盘可视化"},
		Owner:       "mulaRahul", Repo: "keyviz",
		AssetPattern: "keyviz_{version}_windows.msi", AssetKind: "msi",
		// 2.1.x 管理安装解出根锚 keyviz.exe 单文件即全部（Flutter 依赖已成历史，
		// 旧 2.0 的 flutter_windows.dll 由 ZIP 路径自证，不在 spec 里硬要求）。
		Exe: "keyviz.exe",
	}.Spec()
	// v2.0.0a3 是 windows.zip 命名；仅在主匹配式零命中时启用。
	s.Asset.LegacyPattern = "keyviz-v{version}-windows.zip"
	mustRegister(s)
}
