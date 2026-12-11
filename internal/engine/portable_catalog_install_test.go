package engine

import (
	"guixu/internal/spec"
	"os"
	"path/filepath"
	"testing"
)

func TestPortableCatalogInstall(t *testing.T) {
	cases := []struct {
		id, tag, asset, exe string
		files               []string
	}{
		{"mangodisk", "v2.0.1", "MangoDisk-2.0.1-windows-portable.exe", "MangoDisk-windows-portable.exe", nil},
		{"rufus", "v4.8", "rufus-4.8p.exe", "rufus.exe", nil},
		{"quicklook", "4.5.0", "QuickLook-4.5.0.zip", "QuickLook.exe", []string{"QuickLook.Native64.dll", "portable.lock"}},
		{"translucenttb", "2026.2", "TranslucentTB-portable-x64.zip", "TranslucentTB.exe", []string{"ExplorerHooks.dll", "ExplorerTAP.dll", "ProgramLog.dll", "Xaml.dll", "resources.pri"}},
		{"piik", "v1.2.0", "piik-app-windows-amd64.zip", "piik-app.exe", []string{"runtime/native/piik-capture.exe", "runtime/tunnel/cloudflared.exe"}},
		{"dbx", "v1.2.3", "DBX_1.2.3_x64-portable.zip", "DBX.exe", []string{"portable.dbx", "portable-update.json"}},
		{"gonavi", "v1.2.3", "GoNavi-1.2.3-Windows-Amd64-Portable.zip", "GoNavi.exe", nil},
		{"bili23", "v2.15.0", "Bili23-Downloader_2.15.0_windows_x64_portable.zip", "Bili23.exe", []string{"_pystand_static.int", "script/main.py"}},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			s, ok := spec.Get(tc.id)
			if !ok {
				t.Fatal("未登记")
			}
			payload := []byte("MZ test fixture")
			if filepath.Ext(tc.asset) == ".zip" {
				files := map[string]string{"portable/" + tc.exe: string(payload)}
				for _, name := range tc.files {
					files["portable/"+name] = "fixture"
				}
				payload = portableZip(t, files)
			}
			h := testHost(t, newUpstream(t, oneRelease(tc.tag, tc.asset, payload)))
			plan, err := h.Install(s, "", false)
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join(plan.To, tc.exe))
			if err != nil || string(got) != "MZ test fixture" {
				t.Fatalf("主程序落位错误: %v", err)
			}
		})
	}
}
