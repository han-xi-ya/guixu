package aidata

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"guixu/internal/environment/detect"
)

func testHome(t *testing.T) string {
	t.Helper()
	for _, key := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "PI_CONFIG_DIR", "PI_CODING_AGENT_DIR", "PI_PROFILE"} {
		t.Setenv(key, "")
	}
	// OMP_PROFILE has a distinct meaning when set but empty (default).
	old, present := os.LookupEnv("OMP_PROFILE")
	if err := os.Unsetenv("OMP_PROFILE"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if present {
			_ = os.Setenv("OMP_PROFILE", old)
		} else {
			_ = os.Unsetenv("OMP_PROFILE")
		}
	})
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	return home
}

func testFile(t *testing.T, root, name, content string) string {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func inspectRows(t *testing.T, id string) Report {
	t.Helper()
	report, err := Inspect(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func expectRow(t *testing.T, report Report, path string, dir bool, bytes, files int64, coverage ScanCoverage) Row {
	t.Helper()
	for _, row := range report.Rows {
		if !samePath(row.Path, path) {
			continue
		}
		if row.IsDir != dir || row.Bytes != bytes || row.Files != files || row.Coverage != coverage {
			t.Fatalf("row %+v; want dir=%t bytes=%d files=%d coverage=%d", row, dir, bytes, files, coverage)
		}
		return row
	}
	t.Fatalf("missing row %s in %+v", path, report.Rows)
	return Row{}
}

func excludeRow(t *testing.T, report Report, path string) {
	t.Helper()
	for _, row := range report.Rows {
		if samePath(row.Path, path) {
			t.Fatalf("unexpected row: %+v", row)
		}
	}
}

func TestInspectClaudeOverrideKeepsDefaultAndCountsNestedData(t *testing.T) {
	home, override := testHome(t), t.TempDir()
	standard := filepath.Join(home, ".claude")
	t.Setenv("CLAUDE_CONFIG_DIR", override)
	testFile(t, override, "projects/work/history.jsonl", "12345")
	testFile(t, override, "projects/work/memory/a.md", "123")
	settings := testFile(t, override, "settings.json", "not parsed")
	activeConfig := testFile(t, override, ".claude.json", "active")
	originalConfig := testFile(t, home, ".claude.json", "original")
	testFile(t, standard, "sessions/state.json", "1234")
	private := testFile(t, override, ".credentials.json", "private")

	report := inspectRows(t, "claude")
	active := expectRow(t, report, override, true, 31, 5, 0)
	old := expectRow(t, report, standard, true, 4, 1, 0)
	if active.Label == old.Label {
		t.Fatal("current and default roots are indistinguishable")
	}
	expectRow(t, report, filepath.Join(override, "projects"), true, 8, 2, 0)
	expectRow(t, report, settings, false, 10, 1, 0)
	expectRow(t, report, activeConfig, false, 6, 1, 0)
	expectRow(t, report, originalConfig, false, 8, 1, 0)
	excludeRow(t, report, private)
	excludeRow(t, report, filepath.Join(override, "projects", "work"))
}

func TestInspectCodexPreservesDefaultWhenOverrideMissing(t *testing.T) {
	home := testHome(t)
	standard := filepath.Join(home, ".codex")
	config := testFile(t, standard, "config.toml", "config")
	absent := filepath.Join(home, "absent")
	t.Setenv("CODEX_HOME", absent)
	report := inspectRows(t, "codex")
	expectRow(t, report, config, false, 6, 1, 0)
	expectRow(t, report, standard, true, 6, 1, 0)
	excludeRow(t, report, absent)

	current := t.TempDir()
	t.Setenv("CODEX_HOME", current)
	testFile(t, current, "archived_sessions/archive.jsonl", "1234")
	report = inspectRows(t, "codex")
	expectRow(t, report, filepath.Join(current, "archived_sessions"), true, 4, 1, 0)
	expectRow(t, report, config, false, 6, 1, 0)
	excludeRow(t, report, filepath.Join(current, "sessions"))
}

func TestInspectOMPSeparatesProfileAgentAndGlobalStorage(t *testing.T) {
	home, override := testHome(t), t.TempDir()
	standard := filepath.Join(home, ".omp")
	base := filepath.Join(home, "root", "custom")
	profile := filepath.Join(base, "profiles", "work")
	agent := filepath.Join(profile, "agent")
	t.Setenv("PI_CONFIG_DIR", filepath.Join("root", "custom"))
	t.Setenv("PI_CODING_AGENT_DIR", override)
	t.Setenv("PI_PROFILE", "work")
	testFile(t, base, "run/daemon/store", "1234567")
	testFile(t, base, "ghidra/install/bin", "12")
	testFile(t, base, "agent/blobs/blob", "123")
	testFile(t, agent, "sessions/project/transcript.jsonl", "12345")
	config := testFile(t, agent, "config.yml", "secret")
	testFile(t, override, "memories/memory.md", "1234")
	testFile(t, standard, "logs/old.log", "1")

	report := inspectRows(t, detect.ToolOmp)
	expectRow(t, report, base, true, 23, 5, 0)
	expectRow(t, report, filepath.Join(base, "run"), true, 7, 1, 0)
	expectRow(t, report, profile, true, 11, 2, 0)
	active := expectRow(t, report, agent, true, 11, 2, 0)
	expectRow(t, report, config, false, 6, 1, 0)
	expectRow(t, report, filepath.Join(base, "agent", "blobs"), true, 3, 1, 0)
	expectRow(t, report, filepath.Join(standard, "logs"), true, 1, 1, 0)
	other := expectRow(t, report, override, true, 4, 1, 0)

	t.Setenv("OMP_PROFILE", "") // Present but empty disables the legacy profile.
	report = inspectRows(t, detect.ToolOmp)
	current := expectRow(t, report, override, true, 4, 1, 0)
	if current.Label == other.Label || current.Label == active.Label {
		t.Fatal("the profile switch did not change which agent root is current")
	}
	excludeRow(t, report, agent)
}

func makeJunction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.Command("cmd.exe", "/d", "/c", "mklink", "/j", link, target).CombinedOutput(); err != nil {
		t.Fatalf("create junction: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
}

func TestInspectResolvesExplicitRootButSkipsNestedJunctions(t *testing.T) {
	home, root, external := testHome(t), t.TempDir(), t.TempDir()
	alias := filepath.Join(home, "alias")
	makeJunction(t, alias, root)
	t.Setenv("CODEX_HOME", alias)
	testFile(t, root, "sessions/internal", "123")
	testFile(t, external, "foreign", "987654321")
	makeJunction(t, filepath.Join(root, "sessions", "loop"), root)
	makeJunction(t, filepath.Join(root, "archived_sessions"), external)

	report := inspectRows(t, "codex")
	expectRow(t, report, root, true, 3, 1, ScanSkippedSpecial)
	expectRow(t, report, filepath.Join(root, "sessions"), true, 3, 1, ScanSkippedSpecial)
	excludeRow(t, report, alias)
	excludeRow(t, report, filepath.Join(root, "archived_sessions"))
}

func TestInspectDoesNotDiscoverProfileThroughJunction(t *testing.T) {
	home, external := testHome(t), t.TempDir()
	base := filepath.Join(home, ".omp")
	testFile(t, base, "run/state", "123")
	testFile(t, external, "work/agent/sessions/external", "not local")
	makeJunction(t, filepath.Join(base, "profiles"), external)
	t.Setenv("OMP_PROFILE", "work")
	report := inspectRows(t, detect.ToolOmp)
	expectRow(t, report, base, true, 3, 1, ScanSkippedSpecial)
	excludeRow(t, report, filepath.Join(base, "profiles", "work"))
}

func TestInspectCancellation(t *testing.T) {
	home := testHome(t)
	testFile(t, home, ".codex/sessions/real", "123")
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	report, err := Inspect(ctx, "codex")
	if !errors.Is(err, context.DeadlineExceeded) || len(report.Rows) != 0 {
		t.Fatalf("expired deadline yielded %+v, %v", report, err)
	}

	// Cancel at the point where rows have been discovered but no directory
	// scan has run. The path should survive with visibly incomplete statistics.
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	s := inventory{ctx: ctx, roots: make(map[string]string), indices: make(map[string]int)}
	s.discover("codex", home)
	cancel()
	s.measure()
	expectRow(t, Report{s.rows}, filepath.Join(home, ".codex", "sessions"), true, 0, 0, ScanInterrupted)
}

func TestInspectDistinguishesScanLimitFromUnreadable(t *testing.T) {
	root := t.TempDir()
	testFile(t, root, "exact", "123")
	s := inventory{ctx: t.Context(), visited: maxEntries - 1}
	if bytes, files, coverage := s.scanDir(root, 0); bytes != 3 || files != 1 || coverage != 0 {
		t.Fatalf("exact limit: bytes=%d files=%d coverage=%d", bytes, files, coverage)
	}
	if _, _, coverage := s.scanDir(root, 0); coverage != ScanLimited {
		t.Fatalf("above limit: coverage=%d", coverage)
	}
	if _, _, coverage := s.scanDir(filepath.Join(root, "removed"), 0); coverage != ScanUnreadable {
		t.Fatalf("removed directory: coverage=%d", coverage)
	}
	if _, _, coverage := s.scanDir(root, maxDepth); coverage != ScanLimited {
		t.Fatalf("depth limit: coverage=%d", coverage)
	}
}
