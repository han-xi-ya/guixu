package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/procinfo"
	"guixu/internal/spec"
)

// pruneFixture 造一家装着多个版本的假数据根：每个版本目录里 8 字节
// （锚点文件 len(版本) 字节 + 补齐），生效认定由 active 指定（空 = 不认定）。
func pruneFixture(t *testing.T, active string, versions ...string) (removal, spec.Spec) {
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
		if err := os.WriteFile(filepath.Join(dir, "pad.bin"), []byte(strings.Repeat("x", 8-len(v))), 0600); err != nil {
			t.Fatal(err)
		}
		book.RecordInstall(s.ID, v, ledger.TakeoverRecord{})
	}
	if active != "" {
		if err := book.SetActive(s.ID, active, "test"); err != nil {
			t.Fatal(err)
		}
	}
	if err := book.Write(root); err != nil {
		t.Fatal(err)
	}
	return removal{root, func(string) ([]*procinfo.Process, error) { return nil, nil }}, s
}

func stateOf(items []PruneItem, version string) PruneItem {
	for _, it := range items {
		if it.Version == version {
			return it
		}
	}
	return PruneItem{}
}

// 判据：dry-run 只列占用明细，一个字节不删；锚定版本与可删旧版分档如实。
func TestPruneDryRunListsOnly(t *testing.T) {
	r, s := pruneFixture(t, "2", "1", "2", "3")
	before, err := os.ReadFile(ledger.OwnLedgerPath(r.root))
	if err != nil {
		t.Fatal(err)
	}
	items, err := pruneHosted(r.root, r, nil, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("应逐版本一条（保留锚 + 两个可删）：%+v", items)
	}
	if got := stateOf(items, "2"); got.State != PruneKept {
		t.Errorf("生效版没标成保留锚：%+v", got)
	}
	for _, v := range []string{"1", "3"} {
		it := stateOf(items, v)
		if it.State != PrunePlanned {
			t.Errorf("旧版 %s 应列为可删：%+v", v, it)
		}
		if it.Bytes != 8 || !strings.Contains(it.SizeText, "个文件") {
			t.Errorf("可删占用没量好：%+v", it)
		}
	}
	if PruneReclaim(items) != 16 {
		t.Errorf("可回收字节没在后端算好：%d", PruneReclaim(items))
	}
	if !strings.HasPrefix(PruneSummary(items), "预览") {
		t.Errorf("汇总没标明是预览：%s", PruneSummary(items))
	}
	after, err := os.ReadFile(ledger.OwnLedgerPath(r.root))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Error("dry-run 竟改了账本")
	}
	for _, v := range []string{"1", "2", "3"} {
		if _, err := os.Stat(dataroot.VersionDirIn(r.root, s.ID, v)); err != nil {
			t.Errorf("dry-run 竟动了目录 %s：%v", v, err)
		}
	}
}

// 判据：真删只删非生效旧版（走卸载同一口径），保留锚原地不动，账随目录走。
func TestPruneRemovesOldVersionsKeepsAnchor(t *testing.T) {
	r, s := pruneFixture(t, "2", "1", "2", "3")
	items, err := pruneHosted(r.root, r, nil, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := stateOf(items, "2"); got.State != PruneKept {
		t.Fatalf("保留锚没列进结果（预览要看得见留哪个）：%+v", items)
	}
	for _, v := range []string{"1", "3"} {
		if got := stateOf(items, v); got.State != PruneRemoved {
			t.Errorf("旧版 %s 没删成：%+v（红线：保留锚是锚，不是全不动）", v, got)
		}
		if _, err := os.Stat(dataroot.VersionDirIn(r.root, s.ID, v)); !os.IsNotExist(err) {
			t.Errorf("旧版 %s 目录还在：%v", v, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dataroot.VersionDirIn(r.root, s.ID, "2"), s.Layout.Anchor)); err != nil {
		t.Errorf("误删了生效版：%v", err)
	}
	book, err := ledger.ReadOwnLedger(r.root)
	if err != nil {
		t.Fatal(err)
	}
	e := book.Entries[s.ID]
	if e == nil || e.ActiveVersion != "2" || len(e.Versions) != 1 || e.Versions[0] != "2" {
		t.Fatalf("删完账没收敛到锚：%+v", e)
	}
	kept, planned, removed, failed, held := PruneCounts(items)
	if kept != 1 || removed != 2 || planned != 0 || failed != 0 || held != 0 {
		t.Fatalf("计数折错了：kept=%d planned=%d removed=%d failed=%d held=%d", kept, planned, removed, failed, held)
	}
	if PruneReclaim(items) != 16 {
		t.Errorf("回收字节没在后端算好：%d", PruneReclaim(items))
	}
}

// 判据：没有生效锚的家**整家不动** —— 宁可少删，不可错锚（红线：不误删）。
func TestPruneHeldWithoutAnchor(t *testing.T) {
	r, s := pruneFixture(t, "", "1", "2")
	items, err := pruneHosted(r.root, r, []string{s.ID}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].State != PruneHeld {
		t.Fatalf("无锚的家应整家挂起：%+v", items)
	}
	for _, v := range []string{"1", "2"} {
		if _, err := os.Stat(dataroot.VersionDirIn(r.root, s.ID, v)); err != nil {
			t.Errorf("挂起之家竟被动了 %s：%v", v, err)
		}
	}
	if !strings.HasPrefix(PruneSummary(items), "部分完成") {
		t.Errorf("汇总把'未动'演成了没事：%s", PruneSummary(items))
	}
	// 点名一家账上没有的 id：如实挂起，不瞎删。
	unknown, err := pruneHosted(r.root, r, []string{"nosuch"}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(unknown) != 1 || unknown[0].State != PruneHeld {
		t.Errorf("账上没有的家应挂起并报因：%+v", unknown)
	}
}
