package spec

func init() {
	mustRegister(GitHubPortable{
		ID: "escrcpy", NameCN: "escrcpy", Category: "mirror",
		Description: "scrcpy 图形界面，托管 Windows x64 便携版；镜像/控制 Android 设备由用户在本机界面操作。",
		Aliases:     []string{"escrcpy", "scrcpy", "手机投屏", "安卓控制"},
		Owner:       "viarotel-org", Repo: "escrcpy",
		// win-x64.zip 是解包后的便携目录（含内置 scrcpy/adb），比单文件 portable.exe 每次自解压更适合托管落位。
		AssetPattern: "Escrcpy-{version}-win-x64.zip", AssetKind: "zip",
		Exe: "Escrcpy.exe",
		// Electron 应用包，resources/app.asar 是跨版本稳定的落位完整性标志；不钉易变的 node_modules 子路径。
		Required: []string{"resources/app.asar"},
	}.Spec())
}
