package spec

func init() {
	s := GitHubPortable{
		ID: "motty", NameCN: "Motty", Category: "developer",
		Description: "SSH、SFTP 与远程桌面客户端。托管版本共用独立资料，可将已授权的主机只读接入 OMP。",
		Owner:       "t8y2", Repo: "motty",
		AssetKind: "zip", AssetPattern: "motty-{version}-windows-amd64.zip",
		Exe: "motty.exe",
	}.Spec()
	s.Quirks.SharedProfile = "motty-data"
	s.MCP = &MCPRule{Exe: s.Process.Exe, Name: "motty-guixu", Args: []string{"mcp-serve"}, HostScoped: true, UnsetProfileEnv: "MOTTY_DATA_DIR"}
	mustRegister(s)
}
