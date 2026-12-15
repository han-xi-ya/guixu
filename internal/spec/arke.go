package spec

// Arke：Rust + GPUI 的 Windows 文件管理器（github.com/Koimsurai/Arke，AGPL-3.0）。
// 只托管免安装便携版单文件 exe；-setup.exe 安装器与 arm64 版一律不选。
func init() {
	s := GitHubPortable{
		ID: "arke", NameCN: "Arke 文件管理器", Category: "desktop",
		Description: "现代文件管理器：全盘文件名索引秒搜、标签页与双栏对比、预览面板；GPU 渲染大目录不卡。免安装便携版，上游每小时自查更新。",
		Aliases:     []string{"arke", "文件管理器", "文件资源管理器", "file explorer"},
		Owner:       "Koimsurai", Repo: "Arke",
		// 实测 v0.1.0 起资产命名从未变样：arke-<版本>.exe（x64 便携）与
		// arke-<版本>-setup.exe / arke-<版本>-arm64.exe 并挂；
		// 匹配式钉死版本号且以 .exe 收尾，天然排除 -setup 与 arm64。
		AssetPattern: "arke-{version}.exe", AssetKind: "bareExe",
		Exe: "arke.exe",
	}.Spec()
	// 上游窗口类实证 ArkeWindow（弹层另类 ArkeWindow.Popup，按类唤窗不会误中）；
	// 主窗可见且有标题，唤窗判据成立。
	s.Process.WindowClass = "ArkeWindow"
	s.Process.WindowTitleLike = "Arke"
	// 上游标签全部形如 v0.12.3（纯三段 semver）；rc 标签（v0.13.0-rc.3）段数超三，
	// 照此匹配式挡在可装通道外。
	s.Update.TagGlob = "v*.*.*"
	// 实证（上游 docs/system-changes.md）：自带更新约每小时查一次 GitHub，
	// 下载即**原地替换 exe**并重启——托管版本树会被悄悄顶掉，红线 B5 的账实漂移。
	s.Quirks.SelfUpdateConflicts = true
	// 实证（上游 docs/integration.md）：单实例管道——再起一份（哪怕别处的拷贝）
	// 会向已在跑的实例交接后自灭。⇒ 引擎只能唤，不能杀外部起的实例。
	s.Quirks.ExternalInstances = true
	// 便携形态就是一个 exe（数据在 %APPDATA%\Arke / %LOCALAPPDATA%\Arke，不随 exe 落位）。
	s.Quirks.SingleFileImport = true
	mustRegister(s)
}
