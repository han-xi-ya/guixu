package spec

func init() {
	s := GitHubPortable{
		ID: "translucenttb", NameCN: "TranslucentTB", Category: "desktop",
		Description: "自定义任务栏外观，使用 x64 便携版。",
		Owner:       "TranslucentTB", Repo: "TranslucentTB",
		AssetPattern: "*-portable-x64.zip", AssetKind: "zip",
		Exe:      "TranslucentTB.exe",
		Required: []string{"ExplorerHooks.dll", "ExplorerTAP.dll", "ProgramLog.dll", "Xaml.dll", "resources.pri"},
	}.Spec()
	s.Process.WindowClass = "TrayWindow"
	s.Process.ResetHotkey = 2
	mustRegister(s)
}
