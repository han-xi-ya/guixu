package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWslRevealFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "导出 A,B.tar")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	var selected string
	selectFile := func(p string) error { selected = p; return nil }
	if err := wslRevealFileWith(path, selectFile); err != nil || selected != path {
		t.Fatalf("selected %q: %v", selected, err)
	}
	failure := errors.New("shell unavailable")
	if err := wslRevealFileWith(path, func(string) error { return failure }); !errors.Is(err, failure) {
		t.Fatalf("lost launcher error: %v", err)
	}
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	selected = ""
	if err := wslRevealFileWith(path, selectFile); err == nil || !strings.Contains(err.Error(), "移走") || selected != "" {
		t.Fatalf("moved file: selected %q, error %v", selected, err)
	}
	if err := wslRevealFileWith(dir, selectFile); err == nil || selected != "" {
		t.Fatalf("directory: selected %q, error %v", selected, err)
	}
}
