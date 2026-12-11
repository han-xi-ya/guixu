package spec

// GitHubPortable 声明 GitHub Releases 上的常规 Windows 便携软件。
// 有特殊启动、更新或动作约定的软件直接声明 Spec。
type GitHubPortable struct {
	ID          string
	NameCN      string
	Description string
	Category    string
	Aliases     []string
	Hidden      bool

	Owner        string
	Repo         string
	AssetPattern string
	AssetKind    string // zip、bareExe 或 msi（msi 走 msiexec 管理安装解出载荷）
	Exe          string // 安装锚点，同时也是启动文件
	Required     []string
	AnchorAtRoot bool
}

// Spec 展开数据约定，不登记软件，也不探测上游。
func (p GitHubPortable) Spec() Spec {
	return Spec{
		ID:          p.ID,
		NameCN:      p.NameCN,
		Description: p.Description,
		Category:    p.Category,
		Aliases:     p.Aliases,
		Hidden:      p.Hidden,
		Source:      Source{Kind: "Github", Owner: p.Owner, Name: p.Repo},
		Asset:       AssetRule{Pattern: p.AssetPattern, Kind: p.AssetKind},
		Layout: Layout{
			TreePrefix:   p.ID,
			Anchor:       p.Exe,
			Required:     p.Required,
			AnchorAtRoot: p.AnchorAtRoot,
		},
		Process: ProcessRule{Exe: p.Exe},
		Update:  UpdateRule{Channels: []string{"stable"}, RequireOfficialDigest: true},
	}
}
