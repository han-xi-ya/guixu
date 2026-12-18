package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/procinfo"
	"guixu/internal/spec"
)

// 切片 3 的判据：远端面补上的三块本机实况（运行时长 / 落位体积 / 数据目录）。
// 只验新字段，且要顺带确认原有语义（拒因、补行）没被新功能碰坏。

// —— measureTree 三档口径 ——

func TestMeasureTreeCountsFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.bin"), make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.bin"), make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "c.bin"), make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	b, files, say, err := measureTree(dir)
	if err != nil {
		t.Fatal(err)
	}
	if b != 5120 || files != 3 {
		t.Errorf("bytes=%d files=%d，期望 5120 与 3", b, files)
	}
	// 5120 = 5.0（1<<10 档）→ 约 5.0 KB；数全了必须是"约"档
	if say != "约 5.0 KB" {
		t.Errorf("say=%q，期望「约 5.0 KB」", say)
	}
}

func TestMeasureTreeEmptyDir(t *testing.T) {
	b, files, say, err := measureTree(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if b != 0 || files != 0 {
		t.Errorf("空目录给出 b=%d files=%d，期望都是 0", b, files)
	}
	if say != "约 0 B" {
		t.Errorf("say=%q，期望「约 0 B」（确实数完了，是空的）", say)
	}
}

func TestMeasureTreeMissingIsError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-dir")
	b, files, say, err := measureTree(missing)
	if err == nil {
		t.Fatal("目录不存在必须报错，不许折成“数完了”的假象")
	}
	if say != "未统计完" {
		t.Errorf("say=%q，出错档必须是「未统计完」", say)
	}
	if b != 0 || files != 0 {
		t.Errorf("出错时还给数（b=%d files=%d）就是假成功", b, files)
	}
}

func TestMeasureTreeSingleFile(t *testing.T) {
	// spec.Process.DataRelocate 常见形态就是**一枚配置文件**（不是目录），
	// 口径要照样量得出（实测那家配置改道声明指的正是 config 文件）。
	f := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(f, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, files, say, err := measureTree(f)
	if err != nil || b != 5 || files != 1 || say != "约 5 B" {
		t.Errorf("单文件档不对：b=%d files=%d say=%q err=%v", b, files, say, err)
	}
}

// —— ListRemote 的新字段接线 ——

func withSnapshot(t *testing.T, ps ...*procinfo.Process) {
	t.Helper()
	orig := runningSnapshot
	runningSnapshot = func(string) ([]*procinfo.Process, error) { return ps, nil }
	t.Cleanup(func() { runningSnapshot = orig })
}

func TestListRemoteFillsInstalledFacts(t *testing.T) {
	s, _ := spec.Get("airsnip")
	good := portableZip(t, map[string]string{"airsnip.exe": "MZ"})
	own := t.TempDir()

	// 落位 1.1.2：锚点（"MZ"=2 字节）+ 一枚 3070 字节的伴生文件 → 合计 3072
	dir := dataroot.VersionDirIn(own, s.ID, "1.1.2")
	mkLocal(t, dir, s.Layout.Anchor)
	if err := os.WriteFile(filepath.Join(dir, "extra.bin"), make([]byte, 3070), 0o644); err != nil {
		t.Fatal(err)
	}
	led := ledger.NewOwnLedger(own)
	led.RecordTakeover(s.ID, "1.1.2", ledger.TakeoverRecord{
		Kind: ledger.KindAdopt, FromDir: "X:\\old", Files: 2, Bytes: 3072})
	if err := led.SetActive(s.ID, "1.1.2", "测试"); err != nil {
		t.Fatal(err)
	}
	if err := led.Write(own); err != nil {
		t.Fatal(err)
	}

	fixed := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	withSnapshot(t, &procinfo.Process{Path: filepath.Join(dir, s.Process.Exe), StartedAt: fixed.Add(-4*time.Hour - 58*time.Minute)})
	rels := append(oneRelease("v1.1.2", "airsnip-v1.1.2-win-x64.zip", good),
		oneRelease("v1.0.0", "airsnip-v1.0.0-win-x64.zip", good)...)
	h := &Host{OwnRoot: own, Art: newUpstream(t, rels), Now: func() time.Time { return fixed }}

	// 数据改道位指向一个真实存在的临时目录（一枚 5 字节文件）
	dda := t.TempDir()
	if err := os.WriteFile(filepath.Join(dda, "config.toml"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	s2 := s
	s2.Process.DataRelocate = dda

	list, err := h.ListRemote(s2)
	if err != nil {
		t.Fatal(err)
	}
	byVer := map[string]RemoteRow{}
	for _, r := range list.Rows {
		byVer[r.Version] = r
	}
	// 原有语义没被碰坏：两条上游都在，且都标可装
	if len(list.Rows) != 2 || !byVer["1.1.2"].Installable() || !byVer["1.0.0"].Installable() {
		t.Fatalf("行数=%d：%v（不该被新字段弄丢/弄拒）", len(list.Rows), tags(list.Rows))
	}

	run := byVer["1.1.2"]
	if !run.Installed || !run.Active || !run.Running {
		t.Errorf("落位/生效/在场判定不对：%+v", run)
	}
	if run.UptimeText != "4 小时 58 分" {
		t.Errorf("UptimeText=%q，期望「4 小时 58 分」", run.UptimeText)
	}
	if run.InstallSizeBytes != 3072 || run.InstallSizeText != "约 3.0 KB · 2 个文件" {
		t.Errorf("落位体积=%d/%q，期望 3072 与「约 3.0 KB · 2 个文件」",
			run.InstallSizeBytes, run.InstallSizeText)
	}
	if run.DataDirText != dda+" · 存在 · 约 5 B · 1 个文件" {
		t.Errorf("数据目录=%q，期望「%s · 存在 · 约 5 B · 1 个文件」", run.DataDirText, dda)
	}

	// 没落位的行：体积留空（界面上整格不实例化），时长也不许出现
	n := byVer["1.0.0"]
	if n.Installed || n.Running {
		t.Errorf("1.0.0 不该被标成本机状态：%+v", n)
	}
	if n.InstallSizeText != "" || n.InstallSizeBytes != 0 || n.UptimeText != "" {
		t.Errorf("没落位的行给了实况数：%+v", n)
	}
	// 数据目录是"每家一档"，全行同值
	if n.DataDirText != run.DataDirText {
		t.Errorf("DataDirText 行间断了：%q vs %q", n.DataDirText, run.DataDirText)
	}
}

// 启动时刻读不到 → Running 照实为真，时长档必须留空，不是"0 分钟"。
func TestListRemoteUptimeBlankWhenStartUnreadable(t *testing.T) {
	s, _ := spec.Get("airsnip")
	good := portableZip(t, map[string]string{"airsnip.exe": "MZ"})
	own := t.TempDir()
	dir := dataroot.VersionDirIn(own, s.ID, "1.1.2")
	mkLocal(t, dir, s.Layout.Anchor)
	led := ledger.NewOwnLedger(own)
	led.RecordTakeover(s.ID, "1.1.2", ledger.TakeoverRecord{
		Kind: ledger.KindAdopt, FromDir: "X:\\old", Files: 1, Bytes: 2})
	if err := led.SetActive(s.ID, "1.1.2", "测试"); err != nil {
		t.Fatal(err)
	}
	if err := led.Write(own); err != nil {
		t.Fatal(err)
	}
	withSnapshot(t, &procinfo.Process{Path: filepath.Join(dir, s.Process.Exe)})
	h := &Host{OwnRoot: own, Art: newUpstream(t, oneRelease("v1.1.2", "airsnip-v1.1.2-win-x64.zip", good))}

	list, err := h.ListRemote(s)
	if err != nil {
		t.Fatal(err)
	}
	r := list.Rows[0]
	if !r.Running {
		t.Fatal("探针说在场，行上却没标 Running")
	}
	if r.UptimeText != "" {
		t.Errorf("读不到启动时刻却给了时长档 %q —— 不许编", r.UptimeText)
	}
}

// 账上有、盘上没落位目录：体积档只能"未统计完"，不许拿 0 冒充数完的空壳。
func TestListRemoteLedgerWithoutDirIsNotZeroSize(t *testing.T) {
	s, _ := spec.Get("airsnip")
	good := portableZip(t, map[string]string{"airsnip.exe": "MZ"})
	own := t.TempDir() // 只记账，不落目录
	led := ledger.NewOwnLedger(own)
	led.RecordTakeover(s.ID, "1.1.2", ledger.TakeoverRecord{
		Kind: ledger.KindAdopt, FromDir: "X:\\old", Files: 1, Bytes: 2})
	if err := led.Write(own); err != nil {
		t.Fatal(err)
	}
	h := &Host{OwnRoot: own, Art: newUpstream(t, oneRelease("v1.1.2", "airsnip-v1.1.2-win-x64.zip", good))}
	list, err := h.ListRemote(s)
	if err != nil {
		t.Fatal(err)
	}
	r := list.Rows[0]
	if !r.Installed {
		t.Fatal("账上记了却没标 Installed（这是原有语义，不许动）")
	}
	if r.InstallSizeText != "未统计完" || r.InstallSizeBytes != 0 {
		t.Errorf("盘上没目录却给：%d/%q", r.InstallSizeBytes, r.InstallSizeText)
	}
}

// —— 数据改道位的四种输入形态 ——

func TestDataDirTextStates(t *testing.T) {
	base, _ := spec.Get("airsnip")

	// ① 没声明且 Quirks 没置位：留空（界面整件不实例化，不是"无"）
	s := base
	s.Process.DataRelocate = ""
	s.Quirks.DataRelocate = false
	if got := dataDirText(s, ""); got != "" {
		t.Errorf("没声明改道给了 %q，期望留空", got)
	}
	// ② Quirks 说会改道、却没填位置：未知（没得量）
	s = base
	s.Process.DataRelocate = ""
	s.Quirks.DataRelocate = true
	if got := dataDirText(s, ""); got != "未知" {
		t.Errorf("只有怪癖位没路径 gave %q，期望「未知」", got)
	}
	// ③ 声明了但盘上没有：给出路径 + 未知（路径照给，状态不许演成"没数据"）
	missing := filepath.Join(t.TempDir(), "definitely-missing")
	s = base
	s.Process.DataRelocate = missing
	if got := dataDirText(s, ""); got != missing+" · 未知" {
		t.Errorf("不存在 gave %q，期望「%s · 未知」", got, missing)
	}
	// ④ %VAR% 写法要展开（Windows 用 %VAR%，os.ExpandEnv 只认 $VAR），并显示路径
	dir := t.TempDir()
	nested := filepath.Join(dir, "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "x.dat"), make([]byte, 1<<20*2), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GUIXU_SLICE3_DIR", dir)
	s = base
	s.Process.DataRelocate = `%GUIXU_SLICE3_DIR%\nested`
	got := dataDirText(s, "")
	if !strings.Contains(got, nested) || !strings.Contains(got, "存在 · 约 2.0 MB") || !strings.Contains(got, "1 个文件") {
		t.Errorf("百分号变量展开后的数据目录档=%q，期望含「%s · 存在 · 约 2.0 MB · 1 个文件」", got, nested)
	}
	// ⑤ 存在但空着：路径 · 存在 · 约 0 B · 0 个文件（存在≠有内容，各说各的）
	empty := t.TempDir()
	s = base
	s.Process.DataRelocate = empty
	if got := dataDirText(s, ""); got != empty+" · 存在 · 约 0 B · 0 个文件" {
		t.Errorf("空目录档=%q", got)
	}
	// ⑥ SharedProfile 改道（dormant 机制）解析到 <root>/data/<id>
	root := t.TempDir()
	sp := base
	sp.Process.DataRelocate = ""
	sp.Quirks.SharedProfile = "x-data"
	shared := dataroot.FeatureDataDirIn(root, sp.ID)
	if err := os.MkdirAll(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shared, "a"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := dataDirText(sp, root); got != shared+" · 存在 · 约 2 B · 1 个文件" {
		t.Errorf("SharedProfile 档=%q，期望「%s · 存在 · 约 2 B · 1 个文件」", got, shared)
	}
	// ⑦ PortableProfileDir 改道解析到 <root>/<id>
	pp := base
	pp.Process.DataRelocate = ""
	pp.Quirks.PortableProfileDir = true
	ppDir := filepath.Join(root, pp.ID)
	if err := os.MkdirAll(ppDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := dataDirText(pp, root); got != ppDir+" · 存在 · 约 0 B · 0 个文件" {
		t.Errorf("PortableProfileDir 档=%q，期望「%s · 存在 · 约 0 B · 0 个文件」", got, ppDir)
	}
}
