package spec

// frpc 的落位登记：frpc 穿透是内置功能页（不进导航、不进软件管理表），
// 但它的版本目录已经统一落在归墟落位树 `<root>/versions/frpc/<版本>/`，
// 所以必须像 taskbartb 一样在 spec 登记（Hidden）——
// own-layout 要按锚点校验版本目录，own-ledger-truth 要盘上有目录账里有条目。
//
// 版本号口径与落位树一致：目录名不带前导 v（v0.72.1 → 0.72.1），
// 上游发布标签仍保留 v 前缀，只用于发布页与下载地址。
func init() {
	mustRegister(Spec{
		ID:          "frpc",
		NameCN:      "frpc 穿透",
		Description: "以项目为单位管理 fatedier/frp 官方 Windows amd64 客户端：一份配置 = 一个项目 = 一个实例；操作面在「frpc 穿透」专属页。",
		Category:    "network",
		Hidden:      true,
		Source:      Source{Kind: "Github", Owner: "fatedier", Name: "frp"},
		Asset:       AssetRule{Kind: "zip", Pattern: "frp_{version}_windows_amd64.zip"},
		Layout:      Layout{Anchor: "frpc.exe", AnchorAtRoot: true},
		Process:     ProcessRule{Exe: "frpc.exe"},
		Update:      UpdateRule{Channels: []string{"stable"}, RequireOfficialDigest: true},
	})
}
