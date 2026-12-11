package detect

// 检测目录数据（工具下载站与界面分组顺序）。
//
// 工具标识的单源是本包的各 Detector.Name()；envcheck 界面按用途分组、按站点点开下载页，
// 这些目录数据同样以工具名为键，放在检测包内与探测器同源，装配层不重复写工具名。

// EnvSites 是工具名 → 官方下载/文档页。
var EnvSites = map[string]string{
	"git": "https://git-scm.com/downloads/win", "go": "https://go.dev/dl/",
	"dotnet": "https://dotnet.microsoft.com/download", "node": "https://nodejs.org/en/download",
	"java": "https://adoptium.net/", "python": "https://www.python.org/downloads/windows/",
	"npm": "https://docs.npmjs.com/", "pnpm": "https://pnpm.io/", "omp": "https://omp.sh/",
	"protoc-gen-go-grpc": "https://grpc.io/docs/languages/go/quickstart/",
	"claude":             "https://code.claude.com/docs/", "codex": "https://developers.openai.com/codex/cli/",
}

// EnvGroup 是一组工具：Title 是组名，Names 是组内工具名（顺序即界面顺序）。
type EnvGroup struct {
	Title string
	Names []string
}

// EnvGroups 决定分组顺序与组内顺序：按用途排，不按状态排，这样单项刷新不会让卡片在页面上跳来跳去。
// 未列出的工具自动落到「其他」，新增探测器不必同步改这里。
var EnvGroups = []EnvGroup{
	{Title: "版本控制", Names: []string{"git"}},
	{Title: "语言与运行时", Names: []string{"dotnet", "go", "java", "node", "python"}},
	{Title: "包管理器", Names: []string{"npm", "pnpm"}},
	{Title: "Go 工具链", Names: []string{"protoc-gen-go-grpc"}},
	{Title: "AI 命令行", Names: []string{"claude", "codex", "omp"}},
}
