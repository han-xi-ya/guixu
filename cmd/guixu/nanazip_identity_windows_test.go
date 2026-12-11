package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestNanaInspectBundle(t *testing.T) {
	pack := func(entries map[string][]byte) []byte {
		t.Helper()
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		for n, data := range entries {
			f, e := w.Create(n)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = f.Write(data); e != nil {
				t.Fatal(e)
			}
		}
		if e := w.Close(); e != nil {
			t.Fatal(e)
		}
		return b.Bytes()
	}
	id := "40174MouriNaruto.NanaZip"
	pub := "CN=E310A153-74A9-4D81-800B-857A8D58408A"
	v := "1.0.0.0"
	for _, c := range []struct {
		name, publisher, innerVersion, app, arch string
		ok                                       bool
	}{{"ok", pub, v, "NanaZip.Modern", "neutral", true}, {"publisher", "other", v, "NanaZip.Modern", "neutral", false}, {"inner version", pub, "2.0.0.0", "NanaZip.Modern", "neutral", false}, {"app", pub, v, "other", "neutral", false}, {"arch", pub, v, "NanaZip.Modern", "unknown", false}} {
		t.Run(c.name, func(t *testing.T) {
			outer := fmt.Sprintf(`<Bundle><Identity Name="%s" Publisher="%s" Version="%s"/><Packages><Package Type="application" Architecture="%s" FileName="app.msix"/></Packages></Bundle>`, id, c.publisher, v, c.arch)
			inner := fmt.Sprintf(`<Package><Identity Name="%s" Publisher="%s" Version="%s" ProcessorArchitecture="%s"/><Applications><Application Id="%s"/></Applications></Package>`, id, pub, c.innerVersion, c.arch, c.app)
			p := filepath.Join(t.TempDir(), "bundle")
			if e := os.WriteFile(p, pack(map[string][]byte{"AppxMetadata/AppxBundleManifest.xml": []byte(outer), "app.msix": pack(map[string][]byte{"AppxManifest.xml": []byte(inner)})}), 0600); e != nil {
				t.Fatal(e)
			}
			if e := nanaInspect(p, v); (e == nil) != c.ok {
				t.Fatalf("unexpected validation: %v", e)
			}
		})
	}
}
