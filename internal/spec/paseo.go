package spec

// Setup 是 Windows ZIP 名的一部分；不收并列的 NSIS 安装器或 macOS x64 ZIP。
func init() {
	s := GitHubPortable{
		ID: "paseo", NameCN: "Paseo 编排器",
		Description: "托管 Paseo 桌面端的 Windows x64 便携版，用于管理编程智能体",
		Category:    "developer",
		Aliases:     []string{"Paseo Desktop", "coding agent", "智能体编排"},
		Owner:       "getpaseo", Repo: "paseo",
		AssetPattern: "Paseo-Setup-{version}-x64.zip", AssetKind: "zip",
		Exe: "Paseo.exe", Required: []string{"resources/app.asar"}, AnchorAtRoot: true,
	}.Spec()
	s.Update.Channels = []string{"stable", "beta"}
	s.Update.TagGlob = "v*.*.*"
	// 多个程序目录共享当前用户的 Electron 单实例锁，不代表拥有外部实例。
	s.Quirks.ExternalInstances = true
	mustRegister(s)
}
