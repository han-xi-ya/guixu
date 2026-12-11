package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUninstallCLIRejectsAmbiguousRequests(t *testing.T) {
	root := t.TempDir()
	for _, args := range [][]string{
		{"airsnip"},
		{"airsnip", "1", "2"},
		{"airsnip", "1", "--confirm", "airsnip@2"},
		{"airsnip", "1", "--confirm", "airsnip@1", "--dry-run"},
		{"airsnip", "1", "--yes"},
	} {
		if err := runUninstall(append([]string{"--root", root}, args...)); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "state")); !os.IsNotExist(err) {
		t.Fatalf("invalid request touched data root: %v", err)
	}
}
