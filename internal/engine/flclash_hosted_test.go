package engine

import (
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/ledger"
	"guixu/internal/spec"
)

func TestFlClashInstallsOnlyMatchingPortableRelease(t *testing.T) {
	s, ok := spec.Get("flclash")
	if !ok || s.Hidden {
		t.Fatal("FlClash 未在默认目录登记")
	}
	for _, tc := range []struct{ version, asset string }{
		{"0.9.5", "FlClash-0.9.5-windows-amd64-portable.zip"},
		{"0.8.96", "FlClash-0.8.96-windows-amd64.zip"},
	} {
		t.Run(tc.asset, func(t *testing.T) {
			const anchor = "fixture, not executable"
			body := portableZip(t, map[string]string{"FlClash.exe": anchor, "data/config.json": "{}"})
			rels := oneRelease("v"+tc.version, tc.asset, body)
			prefix := "FlClash-" + tc.version
			for _, name := range []string{prefix + "-windows-arm64-portable.zip", prefix + "-windows-amd64-setup.exe", prefix + "beta-windows-amd64.zip"} {
				rels[0].Assets = append([]fakeAsset{{Name: name, Body: []byte(name), Digest: digestOf([]byte(name))}}, rels[0].Assets...)
			}
			h := testHost(t, newUpstream(t, rels))
			p, err := h.Install(s, "", false)
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join(p.To, s.Process.Exe))
			if err != nil || string(got) != anchor {
				t.Fatalf("落位锚点 %q, %v", got, err)
			}
			book, err := ledger.ReadOwnLedger(h.OwnRoot)
			if err != nil || book.Entries[s.ID] == nil {
				t.Fatalf("安装登记缺失: %v", err)
			}
			if rec := book.Entries[s.ID].Takeovers[tc.version]; rec.Asset != tc.asset || rec.ZipSHA256 != hexOf(body) {
				t.Fatalf("安装凭据不符: %+v", rec)
			}
		})
	}
}
