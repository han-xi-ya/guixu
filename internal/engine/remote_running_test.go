package engine

import (
	"path/filepath"
	"testing"
	"time"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/procinfo"
	"guixu/internal/spec"
)

func TestListRemoteRunningAfterVersionSwitch(t *testing.T) {
	s, _ := spec.Get("airsnip")
	body := portableZip(t, map[string]string{s.Layout.Anchor: "MZ"})
	h := testHost(t, newUpstream(t, oneRelease("v2.0.0", "airsnip-v2.0.0-win-x64.zip", body)))
	book := ledger.NewOwnLedger(h.OwnRoot)
	old := filepath.Join(dataroot.VersionDirIn(h.OwnRoot, s.ID, "1.0.0"), "package")
	mkLocal(t, old, s.Layout.Anchor)
	mkLocal(t, dataroot.VersionDirIn(h.OwnRoot, s.ID, "2.0.0"), s.Layout.Anchor)
	for _, v := range []string{"1.0.0", "2.0.0"} {
		book.RecordTakeover(s.ID, v, ledger.TakeoverRecord{Kind: ledger.KindAdopt})
	}
	if err := book.SetActive(s.ID, "1.0.0", "测试"); err != nil {
		t.Fatal(err)
	}
	if err := book.Write(h.OwnRoot); err != nil {
		t.Fatal(err)
	}
	if err := SelectLocalVersion(h.OwnRoot, s.ID, "2.0.0"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	h.Now = func() time.Time { return now }
	withSnapshot(t,
		&procinfo.Process{Path: filepath.Join(old, s.Process.Exe), StartedAt: now.Add(-time.Hour)},
		&procinfo.Process{Path: filepath.Join(t.TempDir(), "2.0.0", s.Process.Exe), StartedAt: now},
	)
	list, err := h.ListRemote(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Rows) != 2 {
		t.Fatalf("版本缺失：%+v", list.Rows)
	}
	active, localOnly := list.Rows[0], list.Rows[1]
	if !active.Active || active.Running || active.UptimeText != "" {
		t.Errorf("外部实例误记为当前版本: %+v", active)
	}
	if localOnly.Version != "1.0.0" || localOnly.Active || !localOnly.Running || localOnly.UptimeText != "1 小时" {
		t.Errorf("切版前的本地实例归属错误: %+v", localOnly)
	}
}
