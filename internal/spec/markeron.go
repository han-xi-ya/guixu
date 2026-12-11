package spec

// AppMarkeron 是装配层（cmd/guixu）引用这家的标识常量：判据
// TestOnlySpecPackageMentionsSoftwareNames 不许 spec 包之外硬编码厂商名。
const AppMarkeron = "markeron"

// MarkerOn 只托管官方 Windows x64 便携 zip：解包即平铺，MarkerOn.exe 与 0 字节
// 便携标记 markeron.portable 同目录成对锚点（激活上游便携模式）。
//
// 实证照抄 旧实现internal/modules/markeron：
//   - 资产名形状 MarkerOn_X.Y.Z_x64_portable.zip、tag 形状 vX.Y.Z，
//     判名恒收官方便携归档，安装器并立不碰（version/downloader.go:116-129，
//     plainSemverTag ^v\d+\.\d+\.\d+$ @ downloader.go:44）；
//   - 锚点自检 exe 非空 + markeron.portable 在场（version/manager.go:22-23、
//     checkPortableLayout @ manager.go:298-307）；
//   - 上游无独立摘要文件，但 GitHub 资产 digest 字段带官方 SHA-256
//     （version/downloader.go:59-61,137-142）—— GitHubPortable 已置
//     RequireOfficialDigest，无摘要不装（红线）。
func init() {
	s := GitHubPortable{
		ID: "markeron", NameCN: "MarkerOn 屏幕标注", Category: "desktop",
		Description: "屏幕标注/白板工具，托管官方 Windows x64 便携版；标注开关走上游单实例协议，归墟只当信使。",
		Aliases:     []string{"markeron", "屏幕标注", "标注", "白板", "marker", "biaozhu", "Annotations"},
		Owner:       "ifer47", Repo: "markeron",
		// 上游 win 侧安装器并立（-setup.exe / _x64-setup.nsis.zip / _zh-CN.msi），
		// 匹配式恒收便携归档；解包平铺是实证形状，形状变了宁可拒装不可猜。
		AssetPattern: "MarkerOn_{version}_x64_portable.zip", AssetKind: "zip",
		Exe: "MarkerOn.exe", AnchorAtRoot: true, Required: []string{"markeron.portable"},
	}.Spec()
	// 只认纯三段 semver 标签（旧实现plainSemverTag 同判据）。
	s.Update.TagGlob = "v*.*.*"
	// Tauri 单实例互斥体与「二次拉起即信使」的投递形状（旧实现instance/prober.go:8）。
	s.Process.Mutex = "com.markeron.app-sim"
	s.Process.Messenger = "secondInstance"
	// 实证：外部起的实例也能接手切换（旧实现service.go:327 external-toggled）
	// ⇒ 信使唤得动它，但它不是归墟的实例：只甄别、不接管、不强杀。
	s.Quirks.ExternalInstances = true
	// 刻意留白：这家没有可编程动作可声明 —— 语义是「切换标注」而不是
	// 「显示主窗」（无 open_window 动作、无 WM_COMMAND 表、无优雅退出通道），
	// 别照抄 airsnip 的动作面；唤窗判据也不声明，界面据此不画唤窗钮。
	// 切换信使与整树强杀见 cmd/guixu/markeron_console_windows.go。
	mustRegister(s)
}
