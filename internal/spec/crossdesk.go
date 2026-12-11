package spec

// CrossDesk 只托管 Windows x64 便携版，不代跑注册服务的系统安装器。
func init() {
	s := GitHubPortable{
		ID: "crossdesk", NameCN: "CrossDesk 远程桌面",
		Description: "一款支持 Web 客户端访问的轻量级跨平台远程桌面软件",
		Category:    "mirror",
		Aliases:     []string{"crossdesk", "远程桌面", "yuancheng", "remote", "desktop"},
		Owner:       "kunkundi", Repo: "crossdesk",
		AssetPattern: "crossdesk-win-x64-portable-*.zip", AssetKind: "zip",
		Exe: "CrossDesk.exe",
	}.Spec()
	// latest 是历版资产的滚动合集，不是一个可安装的版本。
	s.Update.TagGlob = "v*.*.*"
	s.Quirks.ExternalInstances = true
	mustRegister(s)
}
