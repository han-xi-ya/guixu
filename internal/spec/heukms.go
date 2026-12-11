package spec

func init() {
	s := GitHubPortable{
		ID: "heukms", NameCN: "HEU KMS Activator", Category: "system",
		Description: "Windows/Office 激活状态工具。官方只发 RAR（另有 ISO，同内容外壳）——归墟取官方 RAR（GitHub 资产摘要验字节）用系统 bsdtar 解出落位，包内带版本号的主程序归一为定名锚点。清单实证 requireAdministrator（PE 资源取证），故走提权启动；激活类操作本就需要管理员。",
		Owner:       "zbezj", Repo: "HEU_KMS_Activator",
		AssetPattern: "HEU_KMS_Activator_v{version}.rar", AssetKind: "rar",
		Exe: "HEU_KMS_Activator.exe",
	}.Spec()
	// 清单 requireAdministrator → runas 启动（与 airsnip/bcu 同一怪癖口径，数据说话）。
	s.Quirks.Elevate = true
	// 优雅停止打的是 AutoIt **常驻隐藏的脚本宿主窗**（类 "AutoIt v3"，始终挂在被追踪的
	// 启动进程上）；实测对它的 WM_CLOSE 让整份退出（含可见 GUI），1 秒收口。
	// 可见主窗类是 "AutoIt v3 GUI"（标题随版本变），只在提权后出现，不作停止锚。
	s.Process.WindowClass = "AutoIt v3"
	// 声明"有可见窗"→ 界面画唤窗钮，可从最小化还原（实测主窗标题含 HEU KMS Activator）。
	s.Process.WindowTitleLike = "HEU KMS Activator"
	mustRegister(s)
}
