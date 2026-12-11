package spec

func init() {
	s := GitHubPortable{
		ID: "quicklook", NameCN: "QuickLook", Category: "desktop",
		Description: "空格预览文件，使用便携版。",
		Owner:       "QL-Win", Repo: "QuickLook",
		AssetPattern: "QuickLook-{version}.zip", AssetKind: "zip",
		Exe:      "QuickLook.exe",
		Required: []string{"QuickLook.Native64.dll", "portable.lock"},
	}.Spec()
	s.Process.QuitPipePrefix = "QuickLook.App.Pipe."
	s.Process.QuitPipeLine = "QuickLook.App.PipeMessages.Quit||\r\n"
	mustRegister(s)
}
