package ledger

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// seedOwn 在 root 下写一枚有两家软件的账：
// fetch 一条（带官方摘要）+ adopt 两条（一条源目录在根内、一条在根外）。
func seedOwn(t *testing.T, root string) *OwnLedger {
	t.Helper()
	led := NewOwnLedger(root)
	led.RecordInstall("frpc", "0.72.0", TakeoverRecord{
		Tag: "v0.72.0", Asset: "frp.zip", URL: "https://example/frp.zip",
		ZipSHA256: "ab12", ExeSHA256: "cd34", Files: 5, Bytes: 1024, At: "2026-12-01T10:00:00+08:00",
	})
	led.RecordTakeover("airsnip", "0.14.0", TakeoverRecord{
		Kind:    KindAdopt,
		FromDir: filepath.Join(root, "versions", "airsnip", "0.14.0"),
		Files:   3, Bytes: 2048, At: "2026-12-02T10:00:00+08:00",
	})
	led.RecordTakeover("airsnip", "0.15.0", TakeoverRecord{
		Kind:    KindAdopt,
		FromDir: `D:\other\oldroot\airsnip_0.15.0`,
		Files:   4, Bytes: 4096, At: "2026-12-03T10:00:00+08:00",
	})
	if err := led.SetActive("frpc", "0.72.0", "测试认定"); err != nil {
		t.Fatal(err)
	}
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	return led
}

func TestBackupExportImportRoundTrip(t *testing.T) {
	root := t.TempDir()
	want := seedOwn(t, root)

	bak := filepath.Join(t.TempDir(), "backup.json")
	b, err := ExportBackup(root)
	if err != nil {
		t.Fatalf("导出失败: %v", err)
	}
	if err := b.Save(bak); err != nil {
		t.Fatalf("快照落盘失败: %v", err)
	}
	if _, err := os.Stat(bak + ".writing"); !os.IsNotExist(err) {
		t.Error("快照临时文件没清干净")
	}

	// 清空账本（模拟"账丢了"）。
	if err := os.Remove(OwnLedgerPath(root)); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadBackup(bak)
	if err != nil {
		t.Fatalf("读快照失败: %v", err)
	}
	empty := NewOwnLedger(root)
	plan, err := ApplyBackup(loaded, empty, root)
	if err != nil {
		t.Fatalf("导入失败: %v", err)
	}
	if len(plan.AddIDs) != 2 || len(plan.Conflicts) != 0 {
		t.Errorf("空账导入应新增 2 家零冲突，实际: %+v", plan)
	}
	if err := empty.Write(root); err != nil {
		t.Fatal(err)
	}
	got, err := ReadOwnLedger(root)
	if err != nil {
		t.Fatal(err)
	}
	if got.Root != want.Root || !reflect.DeepEqual(got.Entries, want.Entries) {
		t.Errorf("导出→清空→导入回读不一致\nwant %+v\ngot  %+v", want.Entries, got.Entries)
	}
}

func TestBackupPathsRelocateToNewRoot(t *testing.T) {
	old := t.TempDir()
	seedOwn(t, old)
	b, err := ExportBackup(old)
	if err != nil {
		t.Fatal(err)
	}
	// 快照里根内路径必须是便携写法，不许写死旧机绝对路径。
	rec := b.Entries["airsnip"].Takeovers["0.14.0"]
	if len(rec.FromDir) < len(RootRef) || rec.FromDir[:len(RootRef)] != RootRef {
		t.Errorf("根内路径没换成便携写法: %q", rec.FromDir)
	}
	for id, e := range b.Entries {
		for v, r := range e.Takeovers {
			if r.Kind == "" {
				t.Errorf("%s@%s 导出后来源标注为空", id, v)
			}
		}
	}

	fresh := NewOwnLedger("") // 新机器：账不存在，Root 还没有
	plan, err := ApplyBackup(b, fresh, `E:\newmachine\guixu`)
	if err != nil {
		t.Fatal(err)
	}
	moved := fresh.Entries["airsnip"].Takeovers["0.14.0"].FromDir
	if want := filepath.Join(`E:\newmachine\guixu`, "versions", "airsnip", "0.14.0"); moved != want {
		t.Errorf("根内路径没有重定位到新根\ngot  %s\nwant %s", moved, want)
	}
	kept := fresh.Entries["airsnip"].Takeovers["0.15.0"].FromDir
	if kept != `D:\other\oldroot\airsnip_0.15.0` {
		t.Errorf("根外路径应原样保留，实际: %s", kept)
	}
	if len(plan.External) != 1 {
		t.Errorf("外部路径应如实点出 1 条，实际: %v", plan.External)
	}
	if fresh.Root != `E:\newmachine\guixu` {
		t.Errorf("导入应把 Root 补成目标根，实际: %q", fresh.Root)
	}
}

func TestLoadBackupRejectsCorruptOrWrongSchema(t *testing.T) {
	dir := t.TempDir()
	cases := []struct{ name, body string }{
		{"损坏json", `{"kind":"guixu-ledger-backup",`},
		{"不是快照", `{"kind":"something-else","schema":1,"entries":{}}`},
		{"schema不符", `{"kind":"guixu-ledger-backup","schema":99,"entries":{}}`},
		{"空schema", `{"kind":"guixu-ledger-backup","entries":{}}`},
		{"空指针条目", `{"kind":"guixu-ledger-backup","schema":1,"entries":{"a":null}}`},
	}
	for _, tc := range cases {
		p := filepath.Join(dir, tc.name+".json")
		if err := os.WriteFile(p, []byte(tc.body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadBackup(p); err == nil {
			t.Errorf("%s：应拒读，实际成功", tc.name)
		}
	}
	// 不存在的文件 = 失败，不是空快照。
	if _, err := LoadBackup(filepath.Join(dir, "missing.json")); err == nil {
		t.Error("文件不存在应报错，不许折成空快照")
	}
}

func TestBackupExportRejectsCorruptLedger(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(OwnLedgerPath(root), []byte(`{broken`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ExportBackup(root); err == nil {
		t.Error("账坏了应拒绝导出，不许产出半份快照")
	}
}

func TestImportConflictKeepsCurrent(t *testing.T) {
	root := t.TempDir()
	seedOwn(t, root)
	b, err := ExportBackup(root)
	if err != nil {
		t.Fatal(err)
	}
	// 造一份"现账"：airsnip 生效版本不同、frpc 记录被改过、frpc 整家在快照外新增路径。
	cur := NewOwnLedger(root)
	cur.RecordTakeover("airsnip", "0.14.0", TakeoverRecord{
		FromDir: filepath.Join(root, "versions", "airsnip", "0.14.0"),
		Files:   99, Bytes: 99, At: "2026-12-05T00:00:00+08:00",
	})
	if err := cur.SetActive("airsnip", "0.14.0", "现账自己裁的"); err != nil {
		t.Fatal(err)
	}
	// 快照里 airsnip 生效是空（0.15.0 待裁）→ 不该吃掉现账的生效认定。
	clone := CloneOwnLedger(cur)
	plan, err := ApplyBackup(b, clone, root)
	if err != nil {
		t.Fatal(err)
	}
	// 冲突 1 条（airsnip@0.14.0 记录不同）；生效版本快照为空，不算冲突也不覆盖。
	if len(plan.Conflicts) == 0 {
		t.Fatal("记录不同必须列进冲突，实际没有")
	}
	if clone.Entries["airsnip"].ActiveVersion != "0.14.0" {
		t.Errorf("生效版本被覆盖了: %s", clone.Entries["airsnip"].ActiveVersion)
	}
	if clone.Entries["airsnip"].Takeovers["0.14.0"].Bytes != 99 {
		t.Error("现有来源记录被覆盖了")
	}
	// 补的部分照常进来：frpc 整家 + airsnip 的 0.15.0。
	if clone.Entries["frpc"] == nil || len(plan.AddIDs) != 1 || plan.AddIDs[0] != "frpc" {
		t.Errorf("frpc 应整家新增，实际: %+v", plan.AddIDs)
	}
	if _, ok := clone.Entries["airsnip"].Takeovers["0.15.0"]; !ok {
		t.Error("快照独有的 0.15.0 记录应被补进来")
	}
	// ApplyBackup 不许动传入的本体之外还漏改快照。
	if _, ok := b.Entries["airsnip"].Takeovers["0.14.0"]; !ok {
		t.Error("快照被就地改了")
	}
	if b.Entries["airsnip"].Takeovers["0.15.0"].FromDir != `D:\other\oldroot\airsnip_0.15.0` {
		t.Error("快照路径被就地展开污染")
	}
}

func TestImportIdempotentNothingToDo(t *testing.T) {
	root := t.TempDir()
	led := seedOwn(t, root)
	b, err := ExportBackup(root)
	if err != nil {
		t.Fatal(err)
	}
	fresh := NewOwnLedger(root)
	if _, err := ApplyBackup(b, fresh, root); err != nil {
		t.Fatal(err)
	}
	second := CloneOwnLedger(fresh)
	plan, err := ApplyBackup(b, second, root)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.NothingToDo() {
		t.Errorf("同账重放应零缺口，实际: %+v", plan)
	}
	if len(plan.Conflicts) != 0 {
		t.Errorf("同账重放不该报冲突，实际: %v", plan.Conflicts)
	}
	// 对原始账本直接重放也必须零可补项（Kind 已显式、路径同根）。
	cur := CloneOwnLedger(led)
	plan2, err := ApplyBackup(b, cur, root)
	if err != nil {
		t.Fatal(err)
	}
	if !plan2.NothingToDo() || len(plan2.Conflicts) != 0 {
		t.Errorf("原账重放应完全一致，实际: %+v", plan2)
	}
}

// TestBackupMaterializesKind 卡住"来源标注"这条红线：Kind 空值的老记录
// 在快照里必须显式成 adopt（读侧口径本来就如此），不许留空让人猜。
func TestBackupMaterializesKind(t *testing.T) {
	root := t.TempDir()
	led := NewOwnLedger(root)
	led.RecordTakeover("piik", "2.9.0", TakeoverRecord{Bytes: 1, At: "x"})
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	b, err := ExportBackup(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Entries["piik"].Takeovers["2.9.0"].Kind; got != KindAdopt {
		t.Errorf("Kind 空值应显式为 adopt，实际: %q", got)
	}
}

func TestBackupReceiptGaps(t *testing.T) {
	root := t.TempDir()
	led := NewOwnLedger(root)
	led.RecordInstall("nanazip", "1.0.0", TakeoverRecord{Files: 1, At: "x"}) // 缺 ZipSHA256
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	b, err := ExportBackup(root)
	if err != nil {
		t.Fatal(err)
	}
	gaps := b.ReceiptGaps()
	if len(gaps) != 1 || gaps[0] != "nanazip@1.0.0：fetch 记录缺官方摘要 ZipSHA256" {
		t.Errorf("凭据缺口没点出来: %v", gaps)
	}
	// 序列化再读回，保证快照里的字段真的在场。
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	var back Backup
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	rec := back.Entries["nanazip"].Takeovers["1.0.0"]
	if rec.Kind != KindFetch || rec.ZipSHA256 != "" {
		t.Errorf("快照字段丢失: %+v", rec)
	}
}
