package spec

var guoheview = Spec{
	ID:          "guoheview",
	NameCN:      "果核看图",
	Description: "从官网查看便携版发布；可导入已合法取得并核验的解压目录",
	Category:    "desktop",
	Aliases:     []string{"GuoheView", "MagicView", "果核看图"},
	// https://pic.ghxi.com/zh/download 的稳定版清单；同一发布也含安装器与 7z。
	Source:  Source{Kind: "Site", FeedURL: "https://rj.lovestu.com/download/gh_view"},
	Asset:   AssetRule{Kind: "zip", Pattern: "GuoheView_v{version}-便携版.zip"},
	Layout:  Layout{TreePrefix: "guoheview", Anchor: "GuoheView.exe"},
	Process: ProcessRule{Exe: "GuoheView.exe"},
	Update:  UpdateRule{Channels: []string{"stable"}, RequireOfficialDigest: true},
}

func init() {
	// 官网清单实测只有 MD5（2026-12-16）：开弱摘要特例位，口径见 Quirks 注释。
	guoheview.Quirks.MD5OnlyDigest = true
	mustRegister(guoheview)
}
