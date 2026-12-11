package spec

func init() {
	s := GitHubPortable{
		ID: "piik", NameCN: "Piik 屏幕分享", Category: "mirror",
		Description: "屏幕分享工具；安装不启动采集或隧道。",
		Owner:       "TNTcraftHIM", Repo: "Piik",
		AssetPattern: "piik-app-windows-amd64.zip", AssetKind: "zip",
		Exe:      "piik-app.exe",
		Required: []string{"runtime/native/piik-capture.exe", "runtime/tunnel/cloudflared.exe"},
	}.Spec()
	s.Process.SessionOwned = true
	mustRegister(s)
}
