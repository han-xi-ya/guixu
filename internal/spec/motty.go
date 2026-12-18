package spec

func init() {
	s := GitHubPortable{
		ID: "motty", NameCN: "Motty", Category: "developer",
		Description: "SSH、SFTP 与远程桌面客户端。托管版本共用独立资料，可将已授权的主机只读接入 OMP。",
		Owner:       "t8y2", Repo: "motty",
		AssetKind: "zip", AssetPattern: "motty-{version}-windows-amd64.zip",
		Exe: "motty.exe",
	}.Spec()
	// 数据落软件默认 %APPDATA%\motty（C 盘）：换盘/换机不受影响，只升级软件包即可；
	// 不再用 SharedProfile junction 把资料锁进 bundle。声明此位只为托管页显示数据目录。
	// MCP 与 GUI 启动都落到这同一份 C 盘数据（UnsetProfileEnv 清掉 MOTTY_DATA_DIR 覆盖）。
	s.Process.DataRelocate = `%APPDATA%\motty`
	s.MCP = &MCPRule{Exe: s.Process.Exe, Name: "motty-guixu", Args: []string{"mcp-serve"}, HostScoped: true, UnsetProfileEnv: "MOTTY_DATA_DIR"}
	mustRegister(s)
}
