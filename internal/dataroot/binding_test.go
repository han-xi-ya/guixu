package dataroot

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteBindingLeavesTargetUntouched(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "absent")
	path := filepath.Join(root, "guixu.bind")
	if err := writeBinding(path, target); err != nil {
		t.Fatal(err)
	}
	if err := writeBinding(path, "relative"); err == nil {
		t.Fatal("accepted relative directory")
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != target {
		t.Fatalf("binding = %q, %v", b, err)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("target touched: %v", err)
	}
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeBinding(path, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal("unbind changed target:", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("declaration not removed: %v", err)
	}
}
