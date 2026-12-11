package migrate

import (
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/ledger"
	"guixu/internal/spec"
)

func TestLocalSitePortableWrappedDirectory(t *testing.T) {
	s, ok := spec.Get("guoheview")
	if !ok {
		t.Fatal("missing spec")
	}
	base := t.TempDir()
	src, dst := filepath.Join(base, "extracted"), filepath.Join(base, "managed")
	inner := filepath.Join(src, "GuoheViewPortable")
	if err := os.MkdirAll(inner, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "GuoheView_v3.5.0.132-安装包.exe"), []byte("installer"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PreviewLocal(dst, src, "3.5.0.132", s); err == nil {
		t.Fatal("installer-only directory accepted")
	}
	exe := filepath.Join(inner, "GuoheView.exe")
	if err := os.WriteFile(exe, []byte("portable"), 0600); err != nil {
		t.Fatal(err)
	}
	p, apply, err := PreviewLocal(dst, src, "3.5.0.132", s)
	if err != nil {
		t.Fatal(err)
	}
	if err := apply(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(p.To, "GuoheViewPortable", "GuoheView.exe"))
	if err != nil || string(data) != "portable" {
		t.Fatalf("wrapped executable not imported: %q, %v", data, err)
	}
	book, err := ledger.ReadOwnLedger(dst)
	if err != nil {
		t.Fatal(err)
	}
	entry := book.Entries[s.ID]
	if len(entry.Versions) != 1 || entry.Versions[0] != "3.5.0.132" || entry.ActiveVersion != "" {
		t.Fatalf("unexpected imported state: %+v", entry)
	}
}
