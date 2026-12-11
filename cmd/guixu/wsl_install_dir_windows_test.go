package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWslInstallDirectory(t *testing.T) {
	root := t.TempDir()
	pref := filepath.Join(root, "state", "wsl-install-dir")
	first, second := filepath.Join(root, "first"), filepath.Join(root, "second")
	const id = "Debian"
	check := func(override, want string) {
		t.Helper()
		got, err := planInstall(pref, override, id)
		if err != nil || got.base != want {
			t.Fatalf("override %q: got %q, %v; want %q", override, got.base, err, want)
		}
	}
	check("", "")
	for _, dir := range []string{first, second} {
		if err := saveInstallBase(pref, dir); err != nil {
			t.Fatal(err)
		}
		check("", filepath.Join(dir, id))
	}
	check(first, filepath.Join(first, id))
	check("", filepath.Join(second, id))
	if err := saveInstallBase(pref, "relative"); err == nil {
		t.Fatal("saved relative directory")
	}
	check("", filepath.Join(second, id))
	if _, err := planInstall(pref, " ", id); err == nil {
		t.Fatal("invalid override used saved directory")
	}
	if err := os.WriteFile(second, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := planInstall(pref, "", id); err == nil {
		t.Fatal("unusable saved directory accepted")
	}
	for _, corrupt := range []string{"relative", ""} {
		if err := os.WriteFile(pref, []byte(corrupt), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := planInstall(pref, "", id); err == nil {
			t.Fatal("invalid preference fell back to system directory")
		}
		check(first, filepath.Join(first, id))
	}
	if err := saveInstallBase(pref, ""); err != nil {
		t.Fatal(err)
	}
	check("", "")
}
