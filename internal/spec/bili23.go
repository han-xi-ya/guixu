package spec

func init() {
	mustRegister(GitHubPortable{
		ID: "bili23", NameCN: "Bili23 Downloader", Category: "desktop",
		Description: "视频下载器，使用 Windows x64 便携版。",
		Owner:       "ScottSloan", Repo: "Bili23-Downloader",
		AssetPattern: "bili23-downloader_{version}_windows_x64_portable.zip", AssetKind: "zip",
		Exe: "Bili23.exe",
		// 上游多次改打包布局（旧 PyInstaller 的 _pystand_static.int / script/main.py 已随版本消失，
		// 新版换成 bundle/、runtime/），内部路径不稳定；只认锚点 Bili23.exe，不再钉易变的子文件。
	}.Spec())
}
