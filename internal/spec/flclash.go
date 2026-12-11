package spec

// v0.9.5 的 Windows amd64 便携包带 portable 后缀；
// 旧包沿用旧家登记的名字。安装器和其他架构均不接管。
var flclash = Spec{
	ID:          "flclash",
	NameCN:      "FlClash 代理",
	Description: "收纳 Clash 系代理客户端 FlClash",
	Category:    "network",
	Aliases:     []string{"flcash", "clash", "代理", "pental", "daili"},
	Source:      Source{Kind: "Github", Owner: "chen08209", Name: "FlClash"},
	Asset: AssetRule{
		Kind:          "zip",
		Pattern:       "FlClash-{version}-windows-amd64-portable.zip",
		LegacyPattern: "FlClash-{version}-windows-amd64.zip",
	},
	Layout:  Layout{TreePrefix: "flclash", Anchor: "FlClash.exe", AnchorAtRoot: true},
	Process: ProcessRule{Exe: "FlClash.exe"},
	Update:  UpdateRule{Channels: []string{"stable"}, RequireOfficialDigest: true},
	Quirks:  Quirks{SingleInstanceGlobal: true, ExternalInstances: true},
}

func init() { mustRegister(flclash) }
