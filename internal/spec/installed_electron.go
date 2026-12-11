package spec

// InstalledElectronApps lists externally installed applications, not portable packages.
func InstalledElectronApps() []Spec {
	return []Spec{
		{ID: "douzy", NameCN: "Douzy", Description: "多平台视频下载器", Category: "desktop",
			Aliases: []string{"抖音下载", "douzy"}, Source: Source{Kind: "Github", Owner: "jiji262", Name: "douyin-downloader"},
			Layout: Layout{Anchor: "Douzy.exe", Required: []string{"resources/app.asar"}, AnchorAtRoot: true},
			Update: UpdateRule{TagGlob: "desktop-v*"}, Asset: AssetRule{Kind: "nsis", Pattern: "Douzy-Setup-{version}.exe"}, Process: ProcessRule{Exe: "Douzy.exe"}},
		{ID: "recordly", NameCN: "Recordly", Description: "屏幕录制与剪辑", Category: "desktop",
			Aliases: []string{"录屏", "recordly"}, Source: Source{Kind: "Github", Owner: "webadderallorg", Name: "Recordly"},
			Layout: Layout{Anchor: "Recordly.exe", Required: []string{"resources/app.asar"}, AnchorAtRoot: true},
			Update: UpdateRule{TagGlob: "v*"}, Asset: AssetRule{Kind: "nsis", Pattern: "Recordly-windows-x64.exe"}, Process: ProcessRule{Exe: "Recordly.exe"}},
	}
}
