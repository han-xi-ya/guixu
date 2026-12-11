package main

import (
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/spec"
)

func TestInstalledEntryRejectsInstallerAndIncompleteApp(t *testing.T) {
	for _, s := range spec.InstalledElectronApps() {
		t.Run(s.ID, func(t *testing.T) {
			dir := t.TempDir()
			write := func(rel string) {
				path := filepath.Join(dir, rel)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte{1}, 0644); err != nil {
					t.Fatal(err)
				}
			}
			write("Setup.exe")
			if got := installedEntry(dir, s); got != "" {
				t.Fatalf("installer accepted: %s", got)
			}
			write(s.Process.Exe)
			if got := installedEntry(dir, s); got != "" {
				t.Fatalf("incomplete app accepted: %s", got)
			}
			write("resources/app.asar")
			if got := installedEntry(dir, s); got != filepath.Join(dir, s.Process.Exe) {
				t.Fatalf("wrong launch path %q", got)
			}
		})
	}
}
