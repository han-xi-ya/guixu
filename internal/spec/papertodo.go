package spec

func init() {
	s := GitHubPortable{
		ID: "papertodo", NameCN: "PaperTodo 桌面便签", Category: "desktop",
		Description: "桌面待办、Markdown 便签与贴边胶囊。有 .NET 10 桌面运行时时优先选精简版。切换版本不会自动迁移便签。",
		Aliases:     []string{"一张纸", "便签", "待办", "sticky notes"},
		Owner:       "snownico0722", Repo: "PaperTodo",
		AssetPattern: "PaperTodo-v{version}-win-x64-self-contained.exe", AssetKind: "bareExe",
		Exe: "PaperTodo.exe", AnchorAtRoot: true,
	}.Spec()
	s.Asset.DotNetDesktopPattern = "PaperTodo-v{version}-win-x64-no-runtime.exe"
	s.Asset.DotNetDesktopMajor = 10
	s.Process.Mutex = "PaperTodo-SingleInstance-Mutex" // Session-local, not Global\\.
	s.Process.Messenger = "secondInstance"
	s.Process.QuitPipe = "PaperTodo-SingleInstance-Activate"
	// SingleInstanceHelper expects base64(UTF-8 JSON argv), followed by a newline.
	s.Process.QuitPipeLine = "WyItLWV4aXQiXQ==\r\n" // ["--exit"]
	s.Quirks.ExternalInstances = true
	// The portable build uses AppContext.BaseDirectory for its writable data.
	s.Quirks.PreserveVersionData = true
	s.Actions = []Action{
		{Verb: "show", Label: "显示全部便签", LaunchArgs: []string{"--show"}},
		{Verb: "hide", Label: "隐藏全部便签", LaunchArgs: []string{"--hide"}},
	}
	s.QuickVerb = "show"
	mustRegister(s)
}
