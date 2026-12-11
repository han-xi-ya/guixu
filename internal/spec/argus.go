package spec

// Argus：Rust + GPUI Kit 的现代 Windows 任务管理器（github.com/Ray-lea/Argus，AGPL-3.0）。
// 只托管免安装便携版单文件 exe；-setup.exe 安装器与 arm64 版一律不选。
func init() {
	s := GitHubPortable{
		ID: "argus", NameCN: "Argus 任务管理器", Category: "system",
		Description: "现代任务管理器：进程/性能/历史/端口/文件占用；免安装便携版，标准权限即可查看全部进程。",
		Aliases:     []string{"argus", "任务管理器", "task manager"},
		Owner:       "Ray-lea", Repo: "Argus",
		// 实测 v0.8.0：Argus_0.8.0_x64.exe（便携）与 Argus_0.8.0_x64-setup.exe（安装器）并挂；
		// 匹配式钉死版本号且以 .exe 收尾，天然排除 -setup 与 arm64。
		AssetPattern: "Argus_{version}_x64.exe", AssetKind: "bareExe",
		Exe: "argus.exe",
	}.Spec()
	// 上游标签全部形如 v0.8.0（纯三段 semver），预发布不进可装通道。
	s.Update.TagGlob = "v*.*.*"
	s.Quirks.SingleFileImport = true
	mustRegister(s)
}
