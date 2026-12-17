package dataroot

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMigrateFeatureData(t *testing.T) {
	write := func(t *testing.T, root, name, content string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(t *testing.T, root, name, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s: got %q (%v), want %q", name, got, err, want)
		}
	}

	t.Run("moves existing trees and leaves versions and state alone", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "versions/piik/1/piik-app.exe", "exe")
		write(t, root, "state/wechat.json", "account")
		for _, tc := range []struct{ id, file, data string }{
			{"piik", "client.json", "config"}, {"wechat", "photo.jpg", "attachment"}, {"fileshare", "inbox/upload.txt", "received"},
		} {
			write(t, root, filepath.Join(tc.id, tc.file), tc.data)
			for range 2 {
				if err := MigrateFeatureData(root, tc.id); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := os.Lstat(filepath.Join(root, tc.id)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("old %s still exists: %v", tc.id, err)
			}
			check(t, root, filepath.Join("data", tc.id, tc.file), tc.data)
		}
		check(t, root, "versions/piik/1/piik-app.exe", "exe")
		check(t, root, "state/wechat.json", "account")
	})

	t.Run("does not overwrite an existing destination", func(t *testing.T) {
		for _, destination := range []string{"data/fileshare", "data/fileshare/inbox/upload.txt"} {
			root := t.TempDir()
			write(t, root, "fileshare/inbox/upload.txt", "legacy")
			write(t, root, destination, "new")
			if err := MigrateFeatureData(root, "fileshare"); err == nil {
				t.Fatalf("overwrote %s", destination)
			}
			check(t, root, "fileshare/inbox/upload.txt", "legacy")
			check(t, root, destination, "new")
		}
	})

	t.Run("does not replace a file where data should be", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "piik/client.json", "config")
		write(t, root, "data", "unrelated")
		if err := MigrateFeatureData(root, "piik"); err == nil {
			t.Fatal("accepted a data path that is a file")
		}
		check(t, root, "piik/client.json", "config")
		check(t, root, "data", "unrelated")
	})
}
