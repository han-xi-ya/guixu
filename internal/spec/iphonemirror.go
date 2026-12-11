package spec

// iPhoneMirror 托管 Windows x64 便携 ZIP；它是托管目录里第二家投屏软件——
// escrcpy 管安卓，这家管 iPhone/iPad（USB + AirPlay）。Setup exe 与 UxPlay
// 附加包都不进托管：装机走系统向导、形态由 spec 定，不由现场凑。
//
// 上游自带 Automation HTTP API（127.0.0.1:17890，默认关，密钥存 DPAPI）——
// 开不开、给不给密钥由机主在 iPhoneMirror 的开发者工具里决定，归墟不代开。
func init() {
	s := GitHubPortable{
		ID: "iphonemirror", NameCN: "iPhoneMirror 苹果投屏",
		Description: "iPhone/iPad 投屏（USB 与 AirPlay），托管 Windows x64 便携版；投屏与控制由用户在本机界面操作。",
		Category:    "mirror",
		// 机主裁定（2026-12-11）：两家 iOS 投屏放在一起——泛词与 zenlink 共享，
		// 搜「ios投屏/iphone投屏/airplay」两家并排召回。
		Aliases: []string{"iphonemirror", "iphone mirror", "ios投屏", "iphone投屏", "airplay", "苹果投屏", "ipad投屏"},
		Owner:   "RayrenSX", Repo: "iPhoneMirror",
		// 资产名带原始标签的 v（iPhoneMirror-v1.8.3-win-x64.zip），匹配式按归一版本
		// 展开后须把 v 字面补回去；同发布里的 -Setup exe、UxPlay zip、sbom.json
		// 形状都不同名，不会被这条误命中。
		AssetPattern: "iPhoneMirror-v{version}-win-x64.zip", AssetKind: "zip",
		Exe: "iPhoneMirror.exe",
		// 落位完整性标志：托管 ZIP 顶层是单层目录 iPhoneMirror-v<版本>-win-x64/
		// （package_release.ps1 Compress-Archive -LiteralPath $PackageRoot），
		// iPhoneMirror.Core.dll 是跨版本稳定的原生核心，实证于其 RequiredArtifacts。
		Required: []string{"iPhoneMirror.Core.dll"},
	}.Spec()
	// 单实例锁实证：src/App/Services/SingleInstanceCoordinator.cs 的
	// `Local\IPhoneMirror.App.SingleInstance`——Local 前缀是会话级，
	// 故 SingleInstanceGlobal 不置位。
	s.Process.Mutex = `Local\IPhoneMirror.App.SingleInstance`
	// 唤窗：主窗标题多语言后缀不同、前缀恒为 "iPhoneMirror"
	// （MainWindow.xaml Title=WindowTitleConnectivity；zh-CN "iPhoneMirror - iPhone/iPad 投屏"）。
	s.Process.WindowTitleLike = "iPhoneMirror"
	// 便携版自更新走 tools\updater\Apply-ZipUpdate.ps1 就地覆盖程序目录
	// （UpdateInstallerLauncher.cs）——与托管版本树打架，标记为实证。
	s.Quirks.SelfUpdateConflicts = true
	mustRegister(s)
}
