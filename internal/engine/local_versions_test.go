package engine

import (
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/artifact"
	"guixu/internal/dataroot"
	"guixu/internal/ledger"
)

func TestSelectLocalVersionRechecksInstallation(t *testing.T) {
	root := t.TempDir()
	const id, local = "airsnip", "imported-0123456789ab"
	wrapper := filepath.Join(dataroot.VersionDirIn(root, id, local), "portable")
	if err := os.MkdirAll(wrapper, 0755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(wrapper, "airsnip.exe")
	if err := os.WriteFile(exe, []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	sum, err := artifact.HashFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	book := ledger.NewOwnLedger(root)
	book.RecordTakeover(id, local, ledger.TakeoverRecord{ExeSHA256: sum})
	book.RecordTakeover(id, "1.0", ledger.TakeoverRecord{})
	if err := book.SetActive(id, "1.0", ""); err != nil {
		t.Fatal(err)
	}
	if err := book.Write(root); err != nil {
		t.Fatal(err)
	}
	if dir, err := LocalVersionDir(root, book, id, local); err != nil || dir != wrapper {
		t.Fatalf("wrapper directory = %q, err = %v", dir, err)
	}
	if err := os.WriteFile(exe, []byte("replaced"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{local, "1.0", "not-recorded", "../outside"} {
		if err := SelectLocalVersion(root, id, v); err == nil {
			t.Fatalf("accepted invalid installation %q", v)
		}
	}
	check := func(want string) {
		t.Helper()
		b, err := ledger.ReadOwnLedger(root)
		if err != nil {
			t.Fatal(err)
		}
		if got := b.Entries[id].ActiveVersion; got != want {
			t.Fatalf("selection = %q, want %q", got, want)
		}
	}
	check("1.0")
	if err := os.WriteFile(exe, []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := SelectLocalVersion(root, id, local); err != nil {
		t.Fatal(err)
	}
	check(local)
}
