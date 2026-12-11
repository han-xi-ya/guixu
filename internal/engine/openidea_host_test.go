package engine

import (
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/spec"
)

func TestOpenIDEAPortableHosting(t *testing.T) {
	s, ok := spec.Get("openidea")
	if !ok {
		t.Fatal("未登记 OpenIDEA")
	}
	const stable = "0.1.58"
	const nightly = "0.1.59-nightly.20261207"
	const asset = "OpenIDEA_" + stable + "_windows_x64_portable.zip"
	const preAsset = "OpenIDEA_" + nightly + "_windows_x64_portable.zip"
	body := portableZip(t, map[string]string{"openidea.exe": "isolated fixture"})
	portable := func(name string) fakeAsset {
		return fakeAsset{Name: name, Body: body, Digest: digestOf(body)}
	}
	h := testHost(t, newUpstream(t, []fakeRelease{
		{Tag: "v" + nightly, Pre: true, Assets: []fakeAsset{portable(preAsset)}},
		{Tag: "v" + stable, Assets: []fakeAsset{
			portable("OpenIDEA_" + stable + "_windows_arm64_portable.zip"),
			portable(preAsset), portable(asset + ".sha256"), portable(asset + ".sig"), portable(asset),
		}},
	}))
	for _, tc := range []struct{ version, want string }{{"", asset}, {nightly, preAsset}} {
		p, err := h.Install(s, tc.version, true)
		if err != nil {
			t.Fatal(err)
		}
		if p.Asset != tc.want || p.Done || p.SHA256 != hexOf(body) {
			t.Fatalf("预览选包错误：%+v", p)
		}
	}
	entries, err := os.ReadDir(h.OwnRoot)
	if err != nil || len(entries) != 0 {
		t.Fatalf("预览不应落盘：%v %v", entries, err)
	}
	p, err := h.Install(s, stable, false)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.ReadFile(filepath.Join(h.OwnRoot, "versions", "openidea", stable, "openidea.exe"))
	if err != nil || string(exe) != "isolated fixture" || !p.Done {
		t.Fatalf("托管主程序未正确落位：%+v %v", p, err)
	}
}
