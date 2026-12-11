package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestWcfgPreservesOriginalAndRefusesStaleSave(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("USERPROFILE", dir)
	path := filepath.Join(dir, ".wslconfig")
	raw := "\ufeff[wsl2]\r\nmemory = 2GB ; keep\r\ncustomKey = untouched\r\n"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	before, e := wcfgRead(ctx, "")
	if e != nil {
		t.Fatal(e)
	}
	after, e := wcfgSave(ctx, before, wcfgHost[0], "4GB")
	if e != nil {
		t.Fatal(e)
	}
	if after.raw != "\ufeff[wsl2]\r\nmemory = 4GB ; keep\r\ncustomKey = untouched\r\n" {
		t.Fatal(after.raw)
	}
	b, e := os.ReadFile(after.backup)
	if e != nil || string(b) != raw {
		t.Fatal("backup mismatch", e)
	}
	if _, e = wcfgSave(ctx, before, wcfgHost[0], "8GB"); e == nil {
		t.Fatal("stale write accepted")
	}
}
func TestWcfgRejectsInjectedKey(t *testing.T) {
	if _, _, e := wcfgUpdate(wcfgDoc{}, wcfgGuest[0], "true\ncommand=id"); e == nil {
		t.Fatal("accepted extra directive")
	}
}
