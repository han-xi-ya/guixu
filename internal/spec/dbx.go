package spec

func init() {
	s := GitHubPortable{
		ID: "dbx", NameCN: "DBX", Category: "developer",
		Description: "便携数据库客户端；归墟启动的版本共用版本目录外的数据。",
		Owner:       "t8y2", Repo: "dbx",
		AssetPattern: "DBX_{version}_x64-portable.zip", AssetKind: "zip",
		Exe:      "DBX.exe",
		Required: []string{"portable.dbx", "portable-update.json"},
	}.Spec()
	s.Quirks.PortableProfileDir = true
	mustRegister(s)
}
