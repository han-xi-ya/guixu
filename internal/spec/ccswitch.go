package spec

// CC Switch 的便携标记由上游随包发布。只管理程序，不迁移或改写用户配置。
func init() {
	s := GitHubPortable{
		ID: "ccswitch", NameCN: "CC Switch",
		Description: "托管 CC Switch 便携版；供应商与凭据由用户在原版窗口中管理",
		Category:    "developer",
		Aliases:     []string{"cc-switch", "供应商", "Claude Code", "Codex"},
		Owner:       "farion1231", Repo: "cc-switch",
		AssetKind: "zip", AssetPattern: "CC-Switch-v{version}-Windows-Portable.zip",
		Exe: "cc-switch.exe", AnchorAtRoot: true, Required: []string{"portable.ini"},
	}.Spec()
	s.Process.Mutex = "com.ccswitch.desktop-sim"
	s.Process.Messenger = "secondInstance"
	s.Quirks.ExternalInstances = true
	mustRegister(s)
}
