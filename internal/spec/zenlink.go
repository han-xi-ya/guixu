package spec

func init() {
	mustRegister(GitHubPortable{
		ID: "zenlink", NameCN: "ZenLink", Category: "mirror",
		Description: "iOS 投屏与互联，托管 Windows 便携单文件版；投屏/配对由用户在本机界面操作。",
		Aliases:     []string{"zenlink", "ios投屏", "iphone投屏", "airplay"},
		Owner:       "zenvyzenshiro", Repo: "zenlink",
		// Portable.exe 是自包含单文件便携版；Manual.zip 是带源码/构建脚本的开发目录，不适合落位。
		AssetPattern: "ZenLink-v{version}-Portable.exe", AssetKind: "bareExe",
		Exe: "ZenLink.exe",
	}.Spec())
}
