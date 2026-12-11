package dataroot

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStagingCleanupReportsNonemptyParent(t *testing.T) {
	dest := VersionDirIn(t.TempDir(), "demo", "2")
	tmp, finish, err := BeginStaging(dest)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(filepath.Dir(dest), "1")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	cause := errors.New("copy failed")
	err = cause
	finish(&err)
	if !errors.Is(err, cause) || !strings.Contains(err.Error(), filepath.Dir(dest)) {
		t.Fatalf("cleanup error did not identify both failures: %v", err)
	}
	if _, err := os.Stat(tmp); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staging not cleaned: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("other version removed: %v", err)
	}
}

func TestStagingRejectsLinkedAncestor(t *testing.T) {
	root, external := t.TempDir(), t.TempDir()
	if err := os.Symlink(external, VersionsDirIn(root)); err != nil {
		t.Skipf("创建测试目录链接需要权限：%v", err)
	}
	if _, _, err := BeginStaging(VersionDirIn(root, "demo", "2")); err == nil {
		t.Fatal("accepted a linked versions directory")
	}
	entries, err := os.ReadDir(external)
	if err != nil || len(entries) != 0 {
		t.Fatalf("external directory changed: %v, %v", entries, err)
	}
}
