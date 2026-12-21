package migrate

import (
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/ledger"
	"guixu/internal/spec"
)

func TestPreviewSingleFileImport(t *testing.T) {
	s, ok := spec.Get("arke")
	if !ok {
		t.Fatal("missing arke spec")
	}
	root := t.TempDir()
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "arke-0.14.1.exe")
	payload := "MZ arke binary"
	if err := os.WriteFile(src, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	p, apply, err := PreviewLocal(root, src, "", s)
	if err != nil {
		t.Fatal(err)
	}
	if p.Version != "0.14.1" || !p.SingleFile || p.Anchor != "arke.exe" || p.Files != 1 || p.Bytes != int64(len(payload)) {
		t.Fatalf("unexpected plan: %+v", p)
	}
	if _, err := os.Stat(p.To); !os.IsNotExist(err) {
		t.Fatalf("preview wrote destination: %v", err)
	}
	if err := apply(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(p.To, "arke.exe"))
	if err != nil || string(got) != payload {
		t.Fatalf("placed file = %q, %v", got, err)
	}
	book, err := ledger.ReadOwnLedger(root)
	if err != nil {
		t.Fatal(err)
	}
	entry := book.Entries["arke"]
	if len(entry.Versions) != 1 || entry.Versions[0] != "0.14.1" || entry.ActiveVersion != "" {
		t.Fatalf("wrong import record: %+v", entry)
	}
	if rec := entry.Takeovers["0.14.1"]; rec.Kind != ledger.KindAdopt || rec.Files != 1 || rec.FromDir != src {
		t.Fatalf("wrong receipt: %+v", rec)
	}
}

func TestSingleFileImportRejectsChangedSource(t *testing.T) {
	s, _ := spec.Get("arke")
	root := t.TempDir()
	src := filepath.Join(t.TempDir(), "arke-0.14.1.exe")
	if err := os.WriteFile(src, []byte("MZ original"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, apply, err := PreviewLocal(root, src, "", s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("MZ changed size"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := apply(); err == nil {
		t.Fatal("accepted changed single-file inventory")
	}
	if _, err := os.Stat(p.To); !os.IsNotExist(err) {
		t.Fatalf("failed confirmation placed files: %v", err)
	}
}

func TestSingleFileImportRejectsDirectorySpec(t *testing.T) {
	s, _ := spec.Get("airsnip")
	src := filepath.Join(t.TempDir(), "airsnip.exe")
	if err := os.WriteFile(src, []byte("MZ"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PreviewLocal(t.TempDir(), src, "1.0", s); err == nil {
		t.Fatal("accepted file for directory-only import spec")
	}
}

func TestVersionFromFileName(t *testing.T) {
	cases := []struct {
		pattern, name, want string
		wantErr             bool
	}{
		{"arke-{version}.exe", "arke-0.14.1.exe", "0.14.1", false},
		{"arke-{version}.exe", "arke-0.13.0-rc.3 (1).exe", "0.13.0-rc.3", false},
		{"rufus-{version}p.exe", "rufus-4.8p.exe", "4.8", false},
		{"Argus_{version}_x64.exe", "Argus_0.8.0_x64.exe", "0.8.0", false},
		{"sniplite_{version}_portable_x64.exe", "sniplite_1.3.1_portable_x64.exe", "1.3.1", false},
		{"arke-{version}.exe", "arke.exe", "", true},
	}
	for _, tc := range cases {
		got, err := versionFromFileName(tc.pattern, tc.name)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: expected error, got %q", tc.name, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}
}
