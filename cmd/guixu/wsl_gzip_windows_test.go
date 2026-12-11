package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestInstanceGzipExport(t *testing.T) {
	for _, fail := range []bool{false, true} {
		root := t.TempDir()
		p := instancePlan{op: "导出 tar.gz", name: "Fixture", file: filepath.Join(root, "archive.tar.gz")}
		err := p.backup(context.Background(), func(_ context.Context, exe string, args ...string) (string, error) {
			if exe != "wsl.exe" || len(args) != 5 || args[0] != "--export" || args[1] != p.name || !slices.Equal(args[3:], []string{"--format", "tar.gz"}) {
				t.Fatalf("wrong command: %s %v", exe, args)
			}
			if err := os.WriteFile(args[2], []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			if fail {
				return "", errors.New("unsupported format")
			}
			return "", nil
		})
		files, e := os.ReadDir(root)
		if e != nil {
			t.Fatal(e)
		}
		if fail {
			if err == nil || len(files) != 0 {
				t.Fatalf("failed export left files: %v, %v", files, err)
			}
		} else if err != nil || len(files) != 1 || files[0].Name() != "archive.tar.gz" {
			t.Fatalf("missing export: %v %v", files, err)
		}
	}
}
