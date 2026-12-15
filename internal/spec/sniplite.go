package spec

// sniplite：Zig 写的极轻量截图+贴图工具（github.com/MrTangLuyao/sniplite，MIT）。
// 只托管免安装便携版单文件 exe（约 0.5 MB，零运行库）；安装器与带 OCR 大包一律不选。
func init() {
	s := GitHubPortable{
		ID: "sniplite", NameCN: "sniplite 截图贴图", Category: "desktop",
		Description: "极轻量截图贴图：F1 截取、F3 钉图、标注/OCR/长截图/录屏；核心不到 0.5 MB，空闲 11 MB。便携版上游自动更新默认关闭，托管版本树不被顶。",
		Aliases:     []string{"sniplite", "截图", "贴图", "钉图", "screenshot", "pin"},
		Owner:       "MrTangLuyao", Repo: "sniplite",
		// 实测 v1.3.1 起命名未变：sniplite_<版本>_portable_x64.exe 与
		// sniplite_<版本>_portable_with_OCR_x64.exe（12 MB 大包）、
		// sniplite_win_setup_amd64.exe（安装器，名里不带版本）并挂；
		// 匹配式钉死版本号+_portable_x64 收尾，天然排除后两者。
		AssetPattern: "sniplite_{version}_portable_x64.exe", AssetKind: "bareExe",
		Exe: "sniplite.exe",
	}.Spec()
	// 实证（src/platform/windows/win_main.c）：常驻的是消息窗
	// sniplite_next.daemon（HWND_MESSAGE，标题 sniplite）——不在顶层窗枚举里，
	// 温和退出与唤窗都够不着它；可见窗只有截取时的 overlay/picker，转瞬即逝。
	// ⇒ WindowTitleLike 留空：界面不画唤窗钮（与 airsnip 同形，如实）。
	s.Process.WindowClass = "sniplite_next.daemon"
	// 上游标签形如 v1.7.6（三段 semver）；另有 ocr-1/ocr-2 这类模块标签，
	// 照此匹配式挡在可装通道外。
	s.Update.TagGlob = "v*.*.*"
	// 实证（README + win_main.c）：单实例锁是 Local\ 命名空间，再起一份
	// （哪怕别处的拷贝）会向已在跑的 daemon 转发命令后自灭，不抢热键。
	// ⇒ 引擎只能唤，不能杀外部起的实例。
	s.Quirks.ExternalInstances = true
	// 便携形态就是一个 exe，配置是随行 sniplite.ini（win_config.c 实证：
	// 默认落在 exe 同目录，除非机主在软件里显式改址）——与 rufus 的随行
	// rufus.ini 同形，按单文件导入处理。
	s.Quirks.SingleFileImport = true
	// 截图触发面（实证 src/platform/windows/win_cli.c）：daemon 收的是 WM_COPYDATA
	// 的 CLI 转发，**不收 WM_COMMAND**；唯一可编程入口是命令行 `sniplite capture`。
	// 该命令自带冷启动——daemon 不在场时它自己拉一份起来再转发（forward()），
	// 所以"没运行也能一次点成"。不带 --full/--rect 的 capture 即交互式框选，
	// 结果进剪贴板（parse() 实证：无 path 且非 --pin ⇒ 自动加 CLIP）。
	s.Actions = []Action{{
		Verb:       "capture",
		Label:      "截图",
		LaunchArgs: []string{"capture"},
	}}
	// 轮盘/托盘点击 = 直接截图，不再"先启动"。
	s.QuickVerb = "capture"
	mustRegister(s)
}
