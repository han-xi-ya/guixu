package engine

import (
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/spec"
)

func TestCCSwitchPortableInstall(t *testing.T) {
	s, ok := spec.Get("ccswitch")
	if !ok {
		t.Fatal("CC Switch 未登记")
	}
	const name = "CC-Switch-v4.0.51-Windows-Portable.zip"
	const exe = "cc-switch.exe"
	for _, tc := range []struct {
		name  string
		files map[string]string
		valid bool
	}{
		{"portable", map[string]string{exe: "inert", "portable.ini": "upstream marker"}, true},
		{"no-marker", map[string]string{exe: "inert"}, false},
		{"nested-executable", map[string]string{"wrapper/" + exe: "inert", "portable.ini": "marker"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := portableZip(t, tc.files)
			rels := oneRelease("v4.0.51", name, body)
			for _, other := range []string{
				"CC-Switch-v4.0.51-Windows-arm64-Portable.zip",
				"CC-Switch-v4.0.51-Windows.msi",
				"CC-Switch-v4.0.5-Windows-Portable.zip",
			} {
				rels[0].Assets = append(rels[0].Assets, fakeAsset{Name: other, Body: body, Digest: digestOf(body)})
			}
			h := testHost(t, newUpstream(t, rels))
			p, err := h.Install(s, "4.0.51", false)
			if !tc.valid {
				if err == nil {
					t.Fatal("不完整的便携包被当作已安装")
				}
				if _, err := os.Stat(filepath.Join(h.OwnRoot, "versions", s.ID, "4.0.51")); !os.IsNotExist(err) {
					t.Fatalf("拒装后仍占用版本位置：%v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if p.Asset != name || p.ExeSHA256 != hexOf([]byte("inert")) {
				t.Fatalf("安装来源或启动目标错误：%+v", p)
			}
			marker, err := os.ReadFile(filepath.Join(p.To, "portable.ini"))
			if err != nil || string(marker) != "upstream marker" {
				t.Fatalf("便携标记未原样保留：%q，%v", marker, err)
			}
		})
	}
}
