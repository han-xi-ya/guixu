package gates

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
)

// 这两条判据也必须先证明自己抓得住红（红线 D8）。
//
// 判据吃显式的数据根，所以夹具放在 t.TempDir() 里造，
// 不去仓库目录下拉临时的家（那会被别的判据当现场扫到）。

// mkAnchor 在版本目录里放一个锚点文件（用真 spec 声明的名字）。
func mkAnchor(t *testing.T, dir, anchor string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, anchor)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, anchor), []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// 突变：版本目录里没有锚点 ⇒ own-layout 必须红。
func TestOwnLayoutCatchesMissingAnchor(t *testing.T) {
	root := t.TempDir()
	dir := dataroot.VersionDirIn(root, "airsnip", "0.14.0")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 放点别的东西 —— 目录非空但没有可执行体，正是"装了一半"的现场
	if err := os.WriteFile(filepath.Join(dir, "readme.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := ownLayoutIn(root)
	if r.OK || r.Skipped {
		t.Fatalf("没锚点的落位被判成 %v —— 判据抓不住这种红", r.String())
	}
}

// 突变：版本号带前导 v ⇒ 必须红（红线 F5 的口径）。
func TestOwnLayoutCatchesVersionPrefix(t *testing.T) {
	root := t.TempDir()
	dir := dataroot.VersionDirIn(root, "airsnip", "v0.14.0")
	mkAnchor(t, dir, "airsnip.exe")
	r := ownLayoutIn(root)
	if r.OK || r.Skipped {
		t.Fatalf("带前导 v 的版本目录没被判红：%s", r.String())
	}
}

// 突变：中断残留目录混在落位树里 ⇒ 必须红（红线 B2）。
func TestOwnLayoutCatchesIntermediateState(t *testing.T) {
	root := t.TempDir()
	good := dataroot.VersionDirIn(root, "airsnip", "0.14.0")
	mkAnchor(t, good, "airsnip.exe")
	stray := filepath.Join(dataroot.SoftwareDirIn(root, "airsnip"), "0.15.0"+dataroot.TmpInfix+"20261208-190000")
	if err := os.MkdirAll(stray, 0o755); err != nil {
		t.Fatal(err)
	}
	r := ownLayoutIn(root)
	if r.OK || r.Skipped {
		t.Fatalf("接管残留没被判红：%s", r.String())
	}
}

// 突变：versions/ 下直接躺一个文件（实测旧根里就有 zip 与版本目录同级）⇒ 必须红。
func TestOwnLayoutCatchesLooseFile(t *testing.T) {
	root := t.TempDir()
	good := dataroot.VersionDirIn(root, "airsnip", "0.14.0")
	mkAnchor(t, good, "airsnip.exe")
	if err := os.WriteFile(filepath.Join(dataroot.VersionsDirIn(root), "airsnip.zip"), []byte("z"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := ownLayoutIn(root)
	if r.OK || r.Skipped {
		t.Fatalf("落位树里混进裸文件没被判红：%s", r.String())
	}
}

// 突变：落位里有一家没登记 spec ⇒ 必须红（差异面单源，红线 F7 同族）。
func TestOwnLayoutCatchesUnregisteredHome(t *testing.T) {
	root := t.TempDir()
	dir := dataroot.VersionDirIn(root, "notinspec", "1.0.0")
	mkAnchor(t, dir, "whatever.exe")
	r := ownLayoutIn(root)
	if r.OK || r.Skipped {
		t.Fatalf("落位树里冒出未登记 spec 的一家，判据却没红：%s", r.String())
	}
}

func TestUnrecordedPlacementIsNotSkipped(t *testing.T) {
	root := t.TempDir()
	mkAnchor(t, dataroot.VersionDirIn(root, "airsnip", "1.0"), "airsnip.exe")
	r := ownLedgerTruthIn(root)
	if r.OK || r.Skipped || !strings.Contains(r.Message, "airsnip 1.0") {
		t.Fatal(r.String())
	}
}

func TestUnreadableVersionTreeDoesNotPass(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(dataroot.VersionsDirIn(root), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, r := range []Result{ownLayoutIn(root), ownLedgerTruthIn(root)} {
		if r.OK || r.Skipped {
			t.Fatal(r.String())
		}
	}
}

// 干净现场必须绿（否则上面几条红是"永远红"凑出来的）。
func TestOwnLayoutAllowsCleanTree(t *testing.T) {
	root := t.TempDir()
	dir := dataroot.VersionDirIn(root, "airsnip", "0.14.0")
	mkAnchor(t, dir, "airsnip.exe")
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data", "config.toml"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	led := ledger.NewOwnLedger(root)
	led.RecordTakeover("airsnip", "0.14.0", ledger.TakeoverRecord{FromDir: "x", Files: 2, Bytes: 10})
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	if r := ownLedgerTruthIn(root); !r.OK {
		t.Fatalf("账与现场都齐却被判红：%s", r.String())
	}
	if r := ownLayoutIn(root); !r.OK {
		t.Fatalf("干净的落位树被判红：%s", r.String())
	}
}

// 突变：账上记着已接管、盘上却没有 ⇒ 必须红（红线 B5，以现场为准）。
func TestOwnLedgerTruthCatchesPhantomVersion(t *testing.T) {
	root := t.TempDir()
	dir := dataroot.VersionDirIn(root, "airsnip", "0.14.0")
	mkAnchor(t, dir, "airsnip.exe")
	led := ledger.NewOwnLedger(root)
	led.RecordTakeover("airsnip", "0.14.0", ledger.TakeoverRecord{Files: 1, Bytes: 2})
	if err := led.SetActive("airsnip", "0.14.0", "测试"); err != nil {
		t.Fatal(err)
	}
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	// 把目录抹掉 —— 现场变了，账没变
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	r := ownLedgerTruthIn(root)
	if r.OK || r.Skipped {
		t.Fatalf("账上有盘上没，判据没红：%s", r.String())
	}
}

// 突变：盘上有版本目录但账里没登记 ⇒ 必须红（反向漂移也要抓）。
func TestOwnLedgerTruthCatchesUnrecordedVersion(t *testing.T) {
	root := t.TempDir()
	dir := dataroot.VersionDirIn(root, "airsnip", "1.1.1")
	mkAnchor(t, dir, "airsnip.exe")
	// 写一枚**不含这一版**的账（模拟"目录是手摆的，没走接管"）
	led := ledger.NewOwnLedger(root)
	led.RecordTakeover("airsnip", "0.14.0", ledger.TakeoverRecord{Files: 1, Bytes: 2})
	if err := os.MkdirAll(dataroot.VersionDirIn(root, "airsnip", "0.14.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	mkAnchor(t, dataroot.VersionDirIn(root, "airsnip", "0.14.0"), "airsnip.exe")
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	r := ownLedgerTruthIn(root)
	if r.OK || r.Skipped {
		t.Fatalf("盘上有账里没记，判据没红：%s", r.String())
	}
}

// 数据根不存在时必须**跳过**而不是通过（红线 E3）。
func TestOwnGatesSkipWhenNoHome(t *testing.T) {
	ghost := filepath.Join(t.TempDir(), "不存在的数据根")
	if r := ownLayoutIn(ghost); !r.Skipped || r.OK {
		t.Errorf("没有家时 own-layout 应跳过，实际: %s", r.String())
	}
	if r := ownLedgerTruthIn(ghost); !r.Skipped || r.OK {
		t.Errorf("没有账时 own-ledger-truth 应跳过，实际: %s", r.String())
	}
	if r := installReceiptIn(ghost); !r.Skipped || r.OK {
		t.Errorf("没有账时 install-receipt 应跳过，实际: %s", r.String())
	}
}

// --- 判据：legacy-free-runtime ---

// 突变：运行时的包里出现指向旧实现的路径 ⇒ 必须红。
//
// 这条抓的是"旧实现消失那天会崩"的代码：字面量与标识符都算（AST 判，注释不算）。
func TestLegacyFreeCatchesOldRootLiteral(t *testing.T) {
	withTempFile(t, "internal/ui/zzlegacy.go",
		"package ui\n\nconst zzOldRoot = `C:\\Users\\x\\AppData\\Roaming\\hanxi\\hanxidata`\n")
	r := LegacyFreeRuntime()
	if r.OK || r.Skipped {
		t.Fatalf("运行时代码引用了旧数据根，判据却没红：%s", r.String())
	}
	if !strings.Contains(r.Message, "internal/ui") {
		t.Errorf("红字没说清是谁犯的：%s", r.Message)
	}
}

// 突变：运行时包里出现带旧家字样的**标识符** ⇒ 必须红（只查字符串会漏掉这种）。
func TestLegacyFreeCatchesOldRootIdentifier(t *testing.T) {
	withTempFile(t, "internal/engine/zzlegacy.go",
		"package engine\n\nfunc zzReadHanxiLedger() string { return \"\" }\n")
	r := LegacyFreeRuntime()
	if r.OK || r.Skipped {
		t.Fatalf("标识符里藏着旧家引用，判据没红：%s", r.String())
	}
}

// 干净现场必须绿（否则上面两条红是"永远红"凑出来的）。
func TestLegacyFreeAllowsCleanRuntime(t *testing.T) {
	if r := LegacyFreeRuntime(); !r.OK {
		t.Fatalf("运行时代码本来是干净的，却被判红：%s", r.String())
	}
}

// 例外必须写明（红线 F9）：注释里解释"参考了旧家的实证"不算违规。
func TestLegacyFreeAllowsComments(t *testing.T) {
	withTempFile(t, "internal/ui/zzlegacycomment.go",
		"package ui\n\n// 这里的口径参考 旧实现的实证（只借结论，不引代码）。\nfunc zzNoNames() {}\n")
	if r := LegacyFreeRuntime(); !r.OK {
		t.Errorf("只有注释提到旧家就被判红（会把知识挡在门外）：%s", r.String())
	}
}

// --- 判据：install-receipt ---

// 突变：自己装的却没有官方摘要 ⇒ 必须红（无摘要不装这条闸的落账面）。
func TestInstallReceiptCatchesMissingDigest(t *testing.T) {
	root := t.TempDir()
	dir := dataroot.VersionDirIn(root, "airsnip", "1.0.0")
	mkAnchor(t, dir, "airsnip.exe")
	led := ledger.NewOwnLedger(root)
	led.RecordInstall("airsnip", "1.0.0", ledger.TakeoverRecord{
		Files: 1, Bytes: 2, Tag: "v1.0.0", Asset: "a.zip", URL: "http://x/a.zip"})
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	r := installReceiptIn(root)
	if r.OK || r.Skipped {
		t.Fatalf("没摘要的落位凭据没被判红：%s", r.String())
	}
	if !strings.Contains(r.Message, "官方摘要") {
		t.Errorf("红字没说清缺的是摘要：%s", r.Message)
	}
}

// 突变：缺主程序自哈希 ⇒ 红（否则日后说不出 exe 有没有被上游覆盖过）。
func TestInstallReceiptCatchesMissingExeHash(t *testing.T) {
	root := t.TempDir()
	dir := dataroot.VersionDirIn(root, "airsnip", "1.0.0")
	mkAnchor(t, dir, "airsnip.exe")
	led := ledger.NewOwnLedger(root)
	led.RecordInstall("airsnip", "1.0.0", ledger.TakeoverRecord{
		Files: 1, Bytes: 2, Tag: "v1.0.0", Asset: "a.zip", URL: "http://x/a.zip",
		ZipSHA256: strings.Repeat("a", 64)})
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	if r := installReceiptIn(root); r.OK || r.Skipped {
		t.Fatalf("缺主程序自哈希没被判红：%s", r.String())
	}
}

// 突变：来源是个没登记的值 ⇒ 红（新增来源必须同步这条判据）。
func TestInstallReceiptCatchesUnknownKind(t *testing.T) {
	root := t.TempDir()
	dir := dataroot.VersionDirIn(root, "airsnip", "1.0.0")
	mkAnchor(t, dir, "airsnip.exe")
	led := ledger.NewOwnLedger(root)
	led.RecordTakeover("airsnip", "1.0.0", ledger.TakeoverRecord{
		Kind: "teleport", FromDir: "X:\\nowhere", Files: 1, Bytes: 2})
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	if r := installReceiptIn(root); r.OK || r.Skipped {
		t.Fatalf("未知落位来源没被判红：%s", r.String())
	}
}

// 两种来源各自合规时必须绿（否则判据是在逼人删凭据）。
func TestInstallReceiptAllowsBothKinds(t *testing.T) {
	root := t.TempDir()
	fetchDir := dataroot.VersionDirIn(root, "airsnip", "2.0.0")
	mkAnchor(t, fetchDir, "airsnip.exe")
	adoptDir := dataroot.VersionDirIn(root, "airsnip", "1.0.0")
	mkAnchor(t, adoptDir, "airsnip.exe")
	led := ledger.NewOwnLedger(root)
	led.RecordInstall("airsnip", "2.0.0", ledger.TakeoverRecord{
		Files: 1, Bytes: 2, Tag: "v2.0.0", Asset: "a.zip", URL: "http://x/a.zip",
		ZipSHA256: strings.Repeat("a", 64), ExeSHA256: strings.Repeat("b", 64)})
	led.RecordTakeover("airsnip", "1.0.0", ledger.TakeoverRecord{
		Kind: ledger.KindAdopt, FromDir: `X:\somewhere\airsnip_1.0.0`, Files: 1, Bytes: 2})
	if err := led.SetActive("airsnip", "2.0.0", "测试"); err != nil {
		t.Fatal(err)
	}
	if err := led.Write(root); err != nil {
		t.Fatal(err)
	}
	if r := installReceiptIn(root); !r.OK {
		t.Errorf("合规凭据被判红：%s", r.String())
	}
}
