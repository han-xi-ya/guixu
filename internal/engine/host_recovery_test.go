package engine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/procinfo"
)

// 这组判据模拟**进程被打断**（崩溃/断电）后重进现场的三类半态：
//
//	① 下载后崩 / 解包后崩 —— 落位树里的 `.tmp-` 半成品与缓存里的 `.download-*`；
//	② 落位后崩、记账前崩 —— 盘上有版本目录、账上没登记（"落位未记账"）；
//	③ 写账写一半崩 —— `guixu.json.writing` 孤儿临时账本。
//
// 每条都要求：同 id+版本 重进能干净重试、脏临时件被自动回收不留孤儿、
// 装完后账实一致（账上登记的版本盘上真有、盘上的目录账上全记着）。

// 半态②：改名落位成功、写账之前被打断 —— 重进必须回收脏落位并跑完整链。
func TestHostReclaimsPlacementBeforeBooking(t *testing.T) {
	s := airsnipSpec(t)
	body := portableZip(t, map[string]string{"airsnip/" + s.Layout.Anchor: "MZ final"})
	h := testHost(t, newUpstream(t, oneRelease("v1.1.2", "airsnip-v1.1.2-win-x64.zip", body)))

	// 现场：上一单崩在 CommitPlacement 的"改名之后、写账之前"。
	dirt := dataroot.VersionDirIn(h.OwnRoot, s.ID, "1.1.2")
	if err := os.MkdirAll(dirt, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dirt, "half-state.marker")
	if err := os.WriteFile(marker, []byte("crash before booking"), 0o644); err != nil {
		t.Fatal(err)
	}

	plan, err := h.Install(s, "1.1.2", false)
	if err != nil {
		t.Fatalf("落位未记账的半态必须能同 id+版本 干净重试：%v", err)
	}
	if !plan.Done {
		t.Fatal("重入没走完整条链（plan.Done=false）")
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Error("未记账的脏落位没被回收 —— 半态被当成可混用的既有落位")
	}
	if _, err := os.Stat(filepath.Join(plan.To, s.Layout.Anchor)); err != nil {
		t.Errorf("重装的锚点不在位：%v", err)
	}
	noStray(t, h, s.ID, "1.1.2")

	book, err := ledger.ReadOwnLedger(h.OwnRoot)
	if err != nil {
		t.Fatal(err)
	}
	e := book.Entries[s.ID]
	if e == nil || !slices.Contains(e.Versions, "1.1.2") {
		t.Fatalf("账上没记这一版：%+v", e)
	}
	rec := e.Takeovers["1.1.2"]
	if rec.Kind != ledger.KindFetch || !strings.EqualFold(rec.ZipSHA256, hexOf(body)) || rec.Files == 0 {
		t.Fatalf("接管凭据不完整或与上游摘要不符：%+v", rec)
	}

	// 回收只针对**未记账**的目录；已记账的落位重入仍报"已有"，且绝不删改现场。
	touched := filepath.Join(dirt, "user-data.marker")
	if err := os.WriteFile(touched, []byte("installed dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	var exists *AlreadyThereError
	if _, err := h.Install(s, "1.1.2", false); !errors.As(err, &exists) {
		t.Fatalf("重复装已记账版本应报已有，实际：%v", err)
	}
	if _, err := os.Stat(touched); err != nil {
		t.Error("已记账的落位被回收逻辑动了 —— 幂等重入不得碰账上登记过的现场")
	}
}

// 半态②的边界：空目录也算脏落位（旧实现现场就有"装失败留下的空版本目录"），
// 重入必须先回收它，而不是卡在"落位路径已存在，不覆盖"。
func TestHostReclaimsEmptyUnplacedDir(t *testing.T) {
	s := airsnipSpec(t)
	body := portableZip(t, map[string]string{"airsnip/" + s.Layout.Anchor: "MZ final"})
	h := testHost(t, newUpstream(t, oneRelease("v1.1.2", "airsnip-v1.1.2-win-x64.zip", body)))
	if err := os.MkdirAll(dataroot.VersionDirIn(h.OwnRoot, s.ID, "1.1.2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Install(s, "1.1.2", false); err != nil {
		t.Fatalf("未记账的空版本目录挡住了重试：%v", err)
	}
	noStray(t, h, s.ID, "1.1.2")
}

// 半态①：下载后崩 / 解包后崩 —— `.tmp-` 半成品与 `.download-*` 孤儿必须被回收，
// 而与半态无关的缓存条目（KeepZip 留的正式资产、不像临时件的条目）一律不碰。
func TestHostReclaimsStagingAndDownloadResidue(t *testing.T) {
	s := airsnipSpec(t)
	body := portableZip(t, map[string]string{"airsnip/" + s.Layout.Anchor: "MZ final"})
	h := testHost(t, newUpstream(t, oneRelease("v1.1.2", "airsnip-v1.1.2-win-x64.zip", body)))

	home := dataroot.SoftwareDirIn(h.OwnRoot, s.ID)
	// 解包到一半崩：本版的半成品临时落位。
	stale := filepath.Join(home, "1.1.2"+".tmp-deadcase")
	if err := os.MkdirAll(filepath.Join(stale, "debris"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, "debris", "half.zip"), []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 别家版本也崩过一枚 —— 残骸不该等下一次装那一版才清。
	other := filepath.Join(home, "0.9.9.tmp-othercrash")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	// 下载中途崩：缓存里的孤儿临时件。
	cache := filepath.Join(h.OwnRoot, "cache")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(cache, ".download-987654")
	if err := os.WriteFile(dangling, []byte("partial bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 不是本链造的条目：正式资产 + 名字像但不是普通文件的怪东西，都不许动。
	keep := filepath.Join(cache, "airsnip-old-win-x64.zip")
	if err := os.WriteFile(keep, []byte("kept asset"), 0o644); err != nil {
		t.Fatal(err)
	}
	weird := filepath.Join(cache, ".download-not-a-file")
	if err := os.MkdirAll(weird, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := h.Install(s, "1.1.2", false); err != nil {
		t.Fatalf("带着残骸重进应回收后装成：%v", err)
	}
	for _, gone := range []string{stale, other, dangling} {
		if _, err := os.Stat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("中断残骸没被回收：%s", gone)
		}
	}
	for _, alive := range []string{keep, weird} {
		if _, err := os.Stat(alive); err != nil {
			t.Errorf("与半态无关的缓存条目被误删：%s（%v）", alive, err)
		}
	}
	noStray(t, h, s.ID, "1.1.2")
}

// 半态③：写账写一半崩 —— 锁到手后 `.writing` 普通文件必是死单残骸，回收它，
// 账本链（装完还要能卸）不许被孤儿临时账本永久卡死。
func TestLedgerRecoversInterruptedWrite(t *testing.T) {
	s := airsnipSpec(t)
	body := portableZip(t, map[string]string{"airsnip/" + s.Layout.Anchor: "MZ final"})
	h := testHost(t, newUpstream(t, oneRelease("v1.1.2", "airsnip-v1.1.2-win-x64.zip", body)))
	if _, err := h.Install(s, "1.1.2", false); err != nil {
		t.Fatal(err)
	}
	writing := ledger.OwnLedgerPath(h.OwnRoot) + ".writing"
	if err := os.WriteFile(writing, []byte(`{"schema":`), 0o644); err != nil {
		t.Fatal(err) // 半枚账：崩在写临时账本的中途
	}

	// 装链重入不再被挡住，且残骸被回收。
	if _, err := h.Install(s, "1.1.2", false); err == nil {
		t.Fatal("已记账版本重入应报已有，不是成功") // 行为面核对：回收≠放行覆盖
	}
	if err := ledger.WithOwnWrite(h.OwnRoot, func(*ledger.OwnLedger) error { return nil }); err != nil {
		t.Fatalf("孤儿临时账本卡死了写链：%v", err)
	}
	if _, err := os.Stat(writing); !errors.Is(err, os.ErrNotExist) {
		t.Error("中断留下的临时账本没被回收")
	}

	// 卸载链同样不再被半态卡住。
	r := removal{h.OwnRoot, func(string) ([]*procinfo.Process, error) { return nil, nil }}
	if _, err := r.Uninstall(s.ID, "1.1.2", s.ID+"@1.1.2"); err != nil {
		t.Fatalf("账本半态把卸载也卡住了：%v", err)
	}
	book, err := ledger.ReadOwnLedger(h.OwnRoot)
	if err != nil || book.Entries[s.ID] != nil {
		t.Fatalf("卸载后账实不一致：%+v (%v)", book, err)
	}
}
