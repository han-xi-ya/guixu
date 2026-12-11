package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/procinfo"
	"guixu/internal/spec"
)

func removalFixture(t *testing.T, versions ...string) (removal, spec.Spec) {
	t.Helper()
	root := t.TempDir()
	s, ok := spec.Get("airsnip")
	if !ok {
		t.Fatal("missing fixture spec")
	}
	book := ledger.NewOwnLedger(root)
	for _, v := range versions {
		dir := dataroot.VersionDirIn(root, s.ID, v)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, s.Layout.Anchor), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
		book.RecordInstall(s.ID, v, ledger.TakeoverRecord{})
	}
	if err := book.SetActive(s.ID, versions[0], "test"); err != nil {
		t.Fatal(err)
	}
	if err := book.Write(root); err != nil {
		t.Fatal(err)
	}
	return removal{root, func(string) ([]*procinfo.Process, error) { return nil, nil }}, s
}

func TestRemovalConfirmedVersionOnly(t *testing.T) {
	r, s := removalFixture(t, "1", "2")
	p, err := r.Uninstall(s.ID, "1", "")
	if err != nil || !p.Active || p.Last {
		t.Fatalf("preview: %+v %v", p, err)
	}
	if _, err := os.Stat(ledger.OwnLedgerPath(r.root) + ".lock"); !os.IsNotExist(err) {
		t.Fatalf("preview created lock: %v", err)
	}
	if _, err := r.Uninstall(s.ID, "1", s.ID+"@2"); err == nil {
		t.Fatal("wrong confirmation accepted")
	}
	if _, err := r.Uninstall(s.ID, "1", s.ID+"@1"); err != nil {
		t.Fatal(err)
	}
	book, err := ledger.ReadOwnLedger(r.root)
	if err != nil {
		t.Fatal(err)
	}
	e := book.Entries[s.ID]
	if e == nil || e.ActiveVersion != "2" || len(e.Versions) != 1 || e.Versions[0] != "2" || len(e.Takeovers) != 1 {
		t.Fatalf("wrong surviving ledger: %+v", e)
	}
	if _, err := os.Stat(p.Path); !os.IsNotExist(err) {
		t.Fatal("target not removed", err)
	}
	if _, err := r.Uninstall(s.ID, "2", s.ID+"@2"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(p.Path)); !os.IsNotExist(err) {
		t.Fatal("empty home left", err)
	}
}

// 判据：删到只剩两个版本时，计划必须明说"唯一剩余版将定为下次启动"，
// 执行后账里的生效认定真的切过去 —— 这是旧版清理(prune)敢连续删的地基。
func TestRemovalSoleRemainingBecomesNextLaunch(t *testing.T) {
	r, s := removalFixture(t, "1", "2")
	p, err := r.Uninstall(s.ID, "1", "")
	if err != nil {
		t.Fatal(err)
	}
	if p.SoleRemaining != "2" || !p.Active || p.Last {
		t.Fatalf("两版删一没算出唯一剩余版：%+v", p)
	}
	if !strings.Contains(p.String(), "下次启动将使用唯一剩余版本 2") {
		t.Errorf("预览文案没把唯一剩余版说清：%s", p.String())
	}
	if _, err := r.Uninstall(s.ID, "1", s.ID+"@1"); err != nil {
		t.Fatal(err)
	}
	book, err := ledger.ReadOwnLedger(r.root)
	if err != nil {
		t.Fatal(err)
	}
	if got := book.Entries[s.ID].ActiveVersion; got != "2" {
		t.Fatalf("唯一剩余版没被定为下次启动：%s", got)
	}
	// 对照组：三版删中间的非生效版，剩余两个 —— 锚不许被顺手挪走。
	r3, s3 := removalFixture(t, "1", "2", "3")
	p3, err := r3.Uninstall(s3.ID, "2", "")
	if err != nil {
		t.Fatal(err)
	}
	if p3.SoleRemaining != "" || p3.Active {
		t.Fatalf("删非生效版不该出唯一剩余结论：%+v", p3)
	}
	if _, err := r3.Uninstall(s3.ID, "2", s3.ID+"@2"); err != nil {
		t.Fatal(err)
	}
	book3, err := ledger.ReadOwnLedger(r3.root)
	if err != nil {
		t.Fatal(err)
	}
	if got := book3.Entries[s3.ID].ActiveVersion; got != "1" {
		t.Fatalf("删非生效版竟动了生效认定：%s", got)
	}
}

func TestRemovalFailsClosed(t *testing.T) {
	r, s := removalFixture(t, "1")
	target := dataroot.VersionDirIn(r.root, s.ID, "1")
	exe := filepath.Join(target, s.Layout.Anchor)
	for _, tc := range []struct {
		name string
		list []*procinfo.Process
		err  error
	}{
		{"enumeration", nil, errors.New("enumeration failed")},
		{"unknown", []*procinfo.Process{{PID: 7, DetailErr: os.ErrPermission}}, nil},
		{"running", []*procinfo.Process{{PID: 8, Path: exe}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r.find = func(string) ([]*procinfo.Process, error) { return tc.list, tc.err }
			if _, err := r.Uninstall(s.ID, "1", s.ID+"@1"); err == nil {
				t.Fatal("unsafe removal accepted")
			}
			if _, err := os.Stat(exe); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRemovalRechecksAfterRenameAndRollsBack(t *testing.T) {
	r, s := removalFixture(t, "1")
	calls := 0
	r.find = func(string) ([]*procinfo.Process, error) {
		calls++
		if calls > 1 {
			return nil, os.ErrPermission
		}
		return nil, nil
	}
	p, err := r.Uninstall(s.ID, "1", s.ID+"@1")
	if !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), "已还原") {
		t.Fatal("lost rollback reason", err)
	}
	data, err := os.ReadFile(filepath.Join(p.Path, s.Layout.Anchor))
	if err != nil || string(data) != "1" {
		t.Fatal("directory not restored", err)
	}
	book, err := ledger.ReadOwnLedger(r.root)
	if err != nil || book.Entries[s.ID].ActiveVersion != "1" {
		t.Fatal("ledger not preserved", err)
	}
}

func TestRemovalReportsInterruptedAndUnsafePaths(t *testing.T) {
	r, s := removalFixture(t, "1")
	dir := dataroot.VersionDirIn(r.root, s.ID, "1")
	for _, v := range []string{"..", `..\outside`, "1:stream", "1.", "x.removing-2"} {
		if _, err := r.Uninstall(s.ID, v, s.ID+"@"+v); err == nil {
			t.Fatal("accepted unsafe version", v)
		}
	}
	residue := dir + dataroot.RemovingInfix + "1"
	if err := os.Rename(dir, residue); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Uninstall(s.ID, "1", s.ID+"@1"); err == nil || !strings.Contains(err.Error(), residue) {
		t.Fatal("missing interrupted path", err)
	}
	if _, err := os.Stat(filepath.Join(residue, s.Layout.Anchor)); err != nil {
		t.Fatal("destroyed interrupted placement", err)
	}
}

func TestRemovalRefusesNestedLink(t *testing.T) {
	r, s := removalFixture(t, "1")
	outside := t.TempDir()
	link := filepath.Join(dataroot.VersionDirIn(r.root, s.ID, "1"), "shared")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := r.Uninstall(s.ID, "1", s.ID+"@1"); err == nil || !strings.Contains(err.Error(), link) {
		t.Fatalf("link accepted or not identified: %v", err)
	}
}

func TestRemovalRollbackNeverOverwritesNewPlacement(t *testing.T) {
	parent := t.TempDir()
	dir, err := os.OpenRoot(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := dir.Mkdir("1", 0700); err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteFile("1/original", []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	residue := "1" + dataroot.RemovingInfix + "1"
	err = commitRemoval(dir, "1", residue, func() error {
		if err := dir.Mkdir("1", 0700); err != nil {
			t.Fatal(err)
		}
		return os.ErrPermission
	})
	if !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), filepath.Join(parent, residue)) {
		t.Fatalf("missing rollback evidence: %v", err)
	}
	if _, err := dir.Stat(residue + "/original"); err != nil {
		t.Fatal("isolated copy lost", err)
	}
	if _, err := dir.Stat("1/original"); !os.IsNotExist(err) {
		t.Fatal("rollback overwrote a different placement", err)
	}
}
