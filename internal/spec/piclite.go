package spec

func init() {
	mustRegister(GitHubPortable{
		ID: "piclite", NameCN: "PicLite 图轻", Category: "desktop",
		Description: "用图轻在本地压缩图片和 GIF，托管官方 Windows x64 便携版。",
		Aliases:     []string{"图片压缩", "图轻"},
		Owner:       "amiaoapp", Repo: "PicLite",
		AssetPattern: "PicLite-Windows-x64-portable.zip", AssetKind: "zip",
		Exe: "PicLite.exe", AnchorAtRoot: true, Required: []string{"portable.txt"},
	}.Spec())
}
