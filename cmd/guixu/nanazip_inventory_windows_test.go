package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestNanaOfflineInventory(t *testing.T) {
	t.Setenv("LocalAppData", t.TempDir())
	if rows, err := nanaLocalBundles(); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	dir, err := nanaCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"NanaZip_2.0.0.0.msixbundle", "NanaZip_10.0.0.0.msixbundle", ".download-1", "NanaZipPreview_3.0.0.0.msixbundle", "NanaZip_bad.msixbundle"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	protected := filepath.Join(dir, "NanaZip_9.0.0.0.msixbundle")
	if err = os.Mkdir(protected, 0700); err != nil {
		t.Fatal(err)
	}
	rows, err := nanaLocalBundles()
	if err != nil || len(rows) != 2 || rows[0].version != "10.0.0.0" || rows[1].version != "2.0.0.0" {
		t.Fatal(rows, err)
	}
	if _, err = nanaCacheAction(context.Background(), nanaRelease{version: "9.0.0.0"}, "删除缓存"); err == nil {
		t.Fatal("removed directory")
	}
	if _, err = nanaCacheAction(context.Background(), nanaRelease{version: rows[0].version}, "删除缓存"); err != nil {
		t.Fatal(err)
	}
	rows, err = nanaLocalBundles()
	if err != nil || len(rows) != 1 || rows[0].version != "2.0.0.0" {
		t.Fatal(rows, err)
	}
}
