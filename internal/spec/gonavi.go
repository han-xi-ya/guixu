package spec

func init() {
	mustRegister(GitHubPortable{
		ID: "gonavi", NameCN: "GoNavi", Category: "developer",
		Description: "Windows x64 便携数据库客户端。",
		Owner:       "Syngnat", Repo: "GoNavi",
		AssetPattern: "GoNavi-{version}-Windows-Amd64-Portable.zip", AssetKind: "zip",
		Exe: "GoNavi.exe",
	}.Spec())
}
