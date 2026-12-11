package spec

func init() {
	mustRegister(GitHubPortable{
		ID: "mangodisk", NameCN: "MangoDisk", Category: "system",
		Description: "磁盘空间分析与可视化。",
		Owner:       "harry0703", Repo: "MangoDisk",
		AssetPattern: "MangoDisk-{version}-windows-portable.exe", AssetKind: "bareExe",
		Exe: "MangoDisk-windows-portable.exe",
	}.Spec())
}
