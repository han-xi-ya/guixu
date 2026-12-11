package spec

func init() {
	mustRegister(GitHubPortable{
		ID: "motty", NameCN: "Motty", Category: "developer",
		Description: "SSH、SFTP 与远程桌面客户端。便携数据位于版本目录的 motty-data；卸载此版本前请备份。",
		Owner:       "t8y2", Repo: "motty",
		AssetKind: "zip", AssetPattern: "motty-{version}-windows-amd64.zip",
		Exe: "motty.exe",
	}.Spec())
}
