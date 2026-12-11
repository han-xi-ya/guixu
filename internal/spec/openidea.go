package spec

func init() {
	s := GitHubPortable{
		ID: "openidea", NameCN: "OpenIDEA",
		Description: "IntelliJ 风格的集成开发环境",
		Category:    "developer",
		Aliases:     []string{"openidea", "idea", "编特"},
		Owner:       "l0ng-ai", Repo: "openidea",
		AssetPattern: "OpenIDEA_{version}_windows_x64_portable.zip", AssetKind: "zip",
		Exe: "openidea.exe",
	}.Spec()
	s.Update.Channels = []string{"stable", "explicit-prerelease"}
	s.Process.WindowTitleLike = "OpenIDEA"
	s.Quirks.ExternalInstances = true
	s.Quirks.SelfUpdateConflicts = true
	mustRegister(s)
}
