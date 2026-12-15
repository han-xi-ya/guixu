package spec

// Sculta：纯 Rust 无头 3D 建模引擎（github.com/wrong-nebula/sculta，GPL-3.0）。
// 实测 v0.4.7：Windows 资产 sculta-windows-x86_64.zip（4.0 MB，平铺两枚 exe：
// sculta.exe 建模 CLI + sculta-mcp.exe stdio MCP 服务），上游随包发布 .sha256
// 且 Releases API 的 digest 字段与包逐字节相符——满足"无官方摘要不装"红线。
// 无 GUI 形态：eval 跑完即退，MCP 服务由智能体挂载为子进程，归墟只管落位与版本。
func init() {
	s := GitHubPortable{
		ID: "sculta", NameCN: "Sculta 建模引擎", Category: "developer",
		Description: "无头 3D 建模引擎：Sculta-Pipe 脚本建模（布尔/倒角/螺纹/齿轮），导出 glb/step/stl/3mf/svg 并渲染 PNG；无常驻界面，由命令行或 MCP 智能体调用。",
		Aliases:     []string{"sculta", "3d建模", "建模引擎", "cad", "3d model", "齿轮"},
		Owner:       "wrong-nebula", Repo: "sculta",
		// 上游包名不带版本号（同 piik 先例），版本从发布标签取。
		AssetPattern: "sculta-windows-x86_64.zip", AssetKind: "zip",
		Exe:          "sculta.exe",
		Required:     []string{"sculta-mcp.exe"},
		AnchorAtRoot: true,
	}.Spec()
	// 实证（机主现场）：sculta-mcp.exe 零参数起 stdio MCP 服务（4 工具），
	// 归墟托管页据此给出"一键接入 agent"。
	s.MCP = &MCPRule{Exe: "sculta-mcp.exe", Name: "sculta"}
	// 实证：sculta.exe 无参打印用法即退——没有常驻进程形态，"启动"不成立。
	s.Process.Headless = true
	mustRegister(s)
}
