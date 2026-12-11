package spec

func init() {
	s := GitHubPortable{
		ID: "rufus", NameCN: "Rufus", Category: "system",
		Description: "制作可启动 U 盘。写盘需在 Rufus 中手动操作。",
		Owner:       "pbatard", Repo: "rufus",
		AssetPattern: "rufus-{version}p.exe", AssetKind: "bareExe",
		Exe: "rufus.exe",
	}.Spec()
	s.Quirks.SingleFileImport = true
	mustRegister(s)
}
