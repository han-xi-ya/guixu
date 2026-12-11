package gates

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Each fixture substitutes a whole repository; do not run these tests in parallel.
func scanFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	previous := RepoRoot
	RepoRoot = root
	t.Cleanup(func() { RepoRoot = previous })
	return root
}

func requireScanFailure(t *testing.T, got Result, path string) {
	t.Helper()
	if got.OK || got.Skipped || !strings.Contains(filepath.ToSlash(got.Message), filepath.ToSlash(path)) {
		t.Fatalf("expected failure naming %s; got %s", path, got)
	}
}

func TestStructuralGatesRejectMalformedImports(t *testing.T) {
	root := scanFixture(t)
	for _, dir := range legacyFreeDirs {
		if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(root, "internal", "ui", "broken.go")
	if err := os.WriteFile(path, []byte("package ui\nimport (\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, gate := range []func() Result{UINumericSingleSource, LegacyFreeRuntime, DependencyDirection, SyscallContainment} {
		requireScanFailure(t, gate(), path)
	}
}

func TestStructuralGatesRejectMissingScanRoot(t *testing.T) {
	root := scanFixture(t)
	requireScanFailure(t, UINumericSingleSource(), filepath.Join(root, "internal", "ui"))
	requireScanFailure(t, LegacyFreeRuntime(), filepath.Join(root, legacyFreeDirs[0]))
	RepoRoot = filepath.Join(root, "missing")
	requireScanFailure(t, DependencyDirection(), RepoRoot)
	requireScanFailure(t, SyscallContainment(), RepoRoot)
}

func TestDialectBudgetDistinguishesAbsentAndUnreadableLogic(t *testing.T) {
	dir := filepath.Join(scanFixture(t), "internal", "modules", "example")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if got := DialectBudget(); !got.OK {
		t.Fatalf("a module without logic is allowed: %s", got)
	}
	path := filepath.Join(dir, "logic.go")
	if err := os.Mkdir(path, 0755); err != nil {
		t.Fatal(err)
	}
	requireScanFailure(t, DialectBudget(), path)
}
