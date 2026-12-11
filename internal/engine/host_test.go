package engine

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"guixu/internal/artifact"
	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

// 这组判据跑的是**自己托管的整条装链**：清单 → 官方摘要 → 下载 → 解包 → 落位 → 记账。
//
// 上游用本地 httptest 造，形状照实测的 GitHub Releases API：
// `tag_name` / `assets[].digest`（形如 "sha256:<hex>"）/ `assets[].size` /
// `browser_download_url`，并且**同时挂着裸 exe 与 latest.json**（真上游就是三份资产，
// 挑错一个就有事）。这样判据不联网、可重复；真上游那一次实测写在 README 与回报里。

// fakeAsset 是假上游的一个资产（Digest 留空 = 上游没给官方摘要）。
type fakeAsset struct {
	Name   string
	Body   []byte
	Digest string
	// NoDigest 为真时连字段都不发（实测有些 release 就是这样）。
	NoDigest bool
}

// fakeRelease 是假上游的一条发布。
type fakeRelease struct {
	Tag    string
	Pre    bool
	Draft  bool
	Assets []fakeAsset
}

// digestOf 算一份字节的官方摘要样式串。
func digestOf(b []byte) string {
	s := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(s[:])
}

// hexOf 只回十六进制。
func hexOf(b []byte) string { return strings.TrimPrefix(digestOf(b), "sha256:") }

// newUpstream 起假上游并返回取数客户端。
func newUpstream(t *testing.T, rels []fakeRelease) *artifact.Client {
	t.Helper()
	var srv *httptest.Server
	mux := http.NewServeMux()
	files := map[string][]byte{}
	for _, r := range rels {
		for _, a := range r.Assets {
			files[a.Name] = a.Body // 同名资产（如每条发布都带的 latest.json）只注册一次
		}
	}
	mux.HandleFunc("/dl/", func(w http.ResponseWriter, req *http.Request) {
		name := strings.TrimPrefix(req.URL.Path, "/dl/")
		body, ok := files[name]
		if !ok {
			http.NotFound(w, req)
			return
		}
		w.Write(body)
	})
	mux.HandleFunc("/repos/", func(w http.ResponseWriter, req *http.Request) {
		type aj struct {
			Name   string `json:"name"`
			Size   int64  `json:"size"`
			Digest string `json:"digest"`
			URL    string `json:"browser_download_url"`
		}
		type rj struct {
			TagName    string `json:"tag_name"`
			Draft      bool   `json:"draft"`
			Prerelease bool   `json:"prerelease"`
			Published  string `json:"published_at"`
			Assets     []aj   `json:"assets"`
		}
		out := make([]rj, 0, len(rels))
		for _, r := range rels {
			one := rj{TagName: r.Tag, Draft: r.Draft, Prerelease: r.Pre,
				Published: "2026-12-08T00:00:00Z"}
			for _, a := range r.Assets {
				dg := a.Digest
				if a.NoDigest {
					dg = ""
				}
				one.Assets = append(one.Assets, aj{Name: a.Name, Size: int64(len(a.Body)),
					Digest: dg, URL: srv.URL + "/dl/" + a.Name})
			}
			out = append(out, one)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(out)
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &artifact.Client{
		APIBaseURL:  srv.URL,
		Mirrors:     []string{""}, // 资产 URL 已是绝对地址；镜像前缀在这里没意义
		ListTimeout: 5 * time.Second, FetchTimeout: 30 * time.Second,
		UserAgent: "guixu-test",
	}
}

// portableZip 造一个便携包（默认带一层包装目录，实测上游就有这种形状）。
func portableZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	names := make([]string, 0, len(entries))
	for n := range entries {
		names = append(names, n)
	}
	for i := 1; i < len(names); i++ {
		for j := i; j > 0 && names[j] < names[j-1]; j-- {
			names[j], names[j-1] = names[j-1], names[j]
		}
	}
	for _, n := range names {
		f, err := w.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(entries[n])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// oneRelease 造一条"带官方摘要、含裸 exe 与 latest.json 干扰项"的发布。
func oneRelease(tag, assetName string, body []byte) []fakeRelease {
	return []fakeRelease{{Tag: tag, Assets: []fakeAsset{
		{Name: strings.TrimSuffix(assetName, ".zip") + ".exe", Body: []byte("bare"),
			Digest: digestOf([]byte("bare"))},
		{Name: "latest.json", Body: []byte("{}"), Digest: digestOf([]byte("{}"))},
		{Name: assetName, Body: body, Digest: digestOf(body)},
	}}}
}

func testHost(t *testing.T, art *artifact.Client) *Host {
	t.Helper()
	return &Host{
		OwnRoot: t.TempDir(),
		Art:     art,
		Now:     func() time.Time { return time.Date(2026, 12, 8, 19, 30, 0, 0, time.Local) },
	}
}

func airsnipSpec(t *testing.T) spec.Spec {
	t.Helper()
	s, ok := spec.Get("airsnip")
	if !ok {
		t.Fatal("airsnip 的 spec 没登记")
	}
	return s
}

// noStray 检查落位树里除了 expect 没有别的东西（残留即红）。
func noStray(t *testing.T, h *Host, id string, expect ...string) {
	t.Helper()
	entries, err := os.ReadDir(dataroot.SoftwareDirIn(h.OwnRoot, id))
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatal(err)
	}
	for _, e := range entries {
		ok := false
		for _, x := range expect {
			if e.Name() == x {
				ok = true
			}
		}
		if !ok {
			t.Errorf("落位树里有 %s —— 像是失败留下的残留（红线 B2）", e.Name())
		}
	}
}

// 判据 A：整条链跑通 = 两层落位 + 锚点上提到根 + 账里有官方摘要与主程序自哈希。
func TestHostInstallFullChain(t *testing.T) {
	s := airsnipSpec(t)
	body := portableZip(t, map[string]string{
		"airsnip/airsnip.exe": "MZ fake binary",
		"airsnip/LICENSE":     "mit",
		"airsnip/README.md":   "readme",
	})
	h := testHost(t, newUpstream(t, oneRelease("v1.1.2", "airsnip-v1.1.2-win-x64.zip", body)))
	var received, size int64
	h.OnDownload = func(n, total int64) { received, size = n, total }

	plan, err := h.Install(s, "", false)
	if err != nil {
		t.Fatalf("装机失败: %v", err)
	}
	if received != int64(len(body)) || received != size {
		t.Fatalf("install bytes = %d/%d", received, size)
	}
	if plan.Version != "1.1.2" {
		t.Errorf("版本没归一：%q", plan.Version)
	}
	if !strings.EqualFold(plan.SHA256, hexOf(body)) {
		t.Errorf("计划摘要不是上游那份官方摘要：%s vs %s", plan.SHA256, hexOf(body))
	}
	if plan.To != dataroot.VersionDirIn(h.OwnRoot, s.ID, "1.1.2") {
		t.Errorf("落位=%s，不符合两层契约", plan.To)
	}
	if _, err := os.Stat(filepath.Join(plan.To, s.Layout.Anchor)); err != nil {
		t.Errorf("包装层没上提，锚点不在根：%v", err)
	}
	if _, err := os.Stat(filepath.Join(plan.To, "airsnip")); !os.IsNotExist(err) {
		t.Error("上提之后包装层空目录还留着")
	}
	noStray(t, h, s.ID, "1.1.2")

	led, err := ledger.ReadOwnLedger(h.OwnRoot)
	if err != nil {
		t.Fatal(err)
	}
	if got := led.Entries[s.ID].ActiveVersion; got != "1.1.2" {
		t.Fatalf("首次远程安装后下次启动版本为 %q", got)
	}
	rec := led.Entries[s.ID].Takeovers["1.1.2"]
	if rec.Kind != ledger.KindFetch {
		t.Errorf("来源记成 %q，期望 fetch（自己托管）", rec.Kind)
	}
	if rec.ZipSHA256 == "" || rec.ExeSHA256 == "" {
		t.Errorf("凭据缺摘要（判据 install-receipt 会红）：%+v", rec)
	}
	if !strings.EqualFold(rec.ZipSHA256, hexOf(body)) {
		t.Errorf("账里的官方摘要与上游给的不符：%s vs %s", rec.ZipSHA256, hexOf(body))
	}
	if rec.Files != 3 || rec.Bytes != int64(len("MZ fake binary")+len("mit")+len("readme")) {
		t.Errorf("落位规模不对：%+v", rec)
	}
	// **两个字节数必须是两回事**：Bytes = 上游 zip 的下载量，
	// HostedBytes = 解包落位后的量。混成一个数，"包多大"就说不清了。
	if plan.Bytes != int64(len(body)) {
		t.Errorf("Bytes=%d，应为上游 zip 的 %d 字节", plan.Bytes, len(body))
	}
	if plan.HostedBytes != int64(len("MZ fake binary")+len("mit")+len("readme")) {
		t.Errorf("HostedBytes=%d，应为解包后的体量", plan.HostedBytes)
	}
	if plan.HostedBytes == plan.Bytes {
		t.Error("两个字节数相等 —— 大概率是把同一个数抄了两遍（这条判据就是防这个）")
	}
	if rec.Tag != "v1.1.2" || rec.Asset == "" || rec.URL == "" {
		t.Errorf("来源留痕不全：%+v", rec)
	}
	if _, err := os.Stat(filepath.Join(h.cacheDir(), "airsnip-v1.1.2-win-x64.zip")); !os.IsNotExist(err) {
		t.Error("装完还留着下载的 zip —— 默认该清")
	}
}

func TestHostRollsBackWhenLedgerCannotBeWritten(t *testing.T) {
	s := airsnipSpec(t)
	body := portableZip(t, map[string]string{s.Layout.Anchor: "MZ test payload"})
	h := testHost(t, newUpstream(t, oneRelease("v1.1.2", "airsnip-v1.1.2-win-x64.zip", body)))
	blocker := ledger.OwnLedgerPath(h.OwnRoot) + ".writing"
	if err := os.MkdirAll(blocker, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Install(s, "", false); err == nil || !strings.Contains(err.Error(), "已撤回落位") {
		t.Fatalf("install did not report rollback: %v", err)
	}
	noStray(t, h, s.ID)
	book, err := ledger.ReadOwnLedger(h.OwnRoot)
	if err != nil || len(book.Entries) != 0 {
		t.Fatalf("failed install changed the ledger: %+v, %v", book, err)
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Install(s, "", false); err != nil {
		t.Fatalf("retry after rollback: %v", err)
	}
}

// 判据 B：**没有官方摘要的发布不入围**，而且不许留下任何东西。
func TestHostRefusesReleaseWithoutDigest(t *testing.T) {
	s := airsnipSpec(t)
	body := portableZip(t, map[string]string{"airsnip.exe": "MZ"})
	rels := oneRelease("v2.0.0", "airsnip-v2.0.0-win-x64.zip", body)
	rels[0].Assets[0].NoDigest = true
	rels[0].Assets[2].NoDigest = true
	h := testHost(t, newUpstream(t, rels))

	_, err := h.Install(s, "", false)
	if err == nil {
		t.Fatal("没有官方摘要也装上了 —— 无摘要不装这条闸没生效")
	}
	if !strings.Contains(err.Error(), "摘要") {
		t.Errorf("错误没说清是摘要闸拦的（会被误当成网络故障）：%v", err)
	}
	noStray(t, h, s.ID)
}

// 判据 C：**下载内容对不上官方摘要就拒装**，家里干净。
func TestHostRejectsDigestMismatch(t *testing.T) {
	s := airsnipSpec(t)
	body := portableZip(t, map[string]string{"airsnip.exe": "MZ real"})
	rels := oneRelease("v1.2.0", "airsnip-v1.2.0-win-x64.zip", body)
	rels[0].Assets[2].Digest = "sha256:" + strings.Repeat("f", 64) // 假摘要（篡改/镜像使坏）
	h := testHost(t, newUpstream(t, rels))

	_, err := h.Install(s, "", false)
	if err == nil {
		t.Fatal("摘要不符还装上了")
	}
	if !errors.Is(err, artifact.ErrDigestMismatch) && !strings.Contains(err.Error(), "摘要") {
		t.Errorf("错误没指明是摘要不符（不能把篡改说成断线）：%v", err)
	}
	noStray(t, h, s.ID)
	if _, derr := os.Stat(ledger.OwnLedgerPath(h.OwnRoot)); !os.IsNotExist(derr) {
		t.Error("没装成却写了账")
	}
}

// 判据 D：zip 里的 ZipSlip 条目必须被拒，且不能写到目录外面。
func TestHostRejectsZipSlip(t *testing.T) {
	s := airsnipSpec(t)
	body := portableZip(t, map[string]string{
		"airsnip.exe":     "MZ",
		"../../pwned.txt": "escape",
	})
	h := testHost(t, newUpstream(t, oneRelease("v1.3.0", "airsnip-v1.3.0-win-x64.zip", body)))

	_, err := h.Install(s, "", false)
	if err == nil {
		t.Fatal("ZipSlip 条目没被拒")
	}
	if !strings.Contains(err.Error(), "ZipSlip") {
		t.Errorf("错误没说清是 ZipSlip 闸拦的：%v", err)
	}
	for _, p := range []string{
		filepath.Join(h.OwnRoot, "pwned.txt"),
		filepath.Join(filepath.Dir(h.OwnRoot), "pwned.txt"),
	} {
		if _, serr := os.Stat(p); !os.IsNotExist(serr) {
			t.Errorf("恶意条目逃到目录外：%s", p)
		}
	}
	noStray(t, h, s.ID)
}

// 判据 E：同版本重复装不许覆盖。
func TestHostNeverOverwritesInstalled(t *testing.T) {
	s := airsnipSpec(t)
	body := portableZip(t, map[string]string{"airsnip.exe": "MZ first"})
	h := testHost(t, newUpstream(t, oneRelease("v1.0.0", "airsnip-v1.0.0-win-x64.zip", body)))
	if _, err := h.Install(s, "", false); err != nil {
		t.Fatal(err)
	}
	_, err := h.Install(s, "1.0.0", false)
	var exists *AlreadyThereError
	if !errors.As(err, &exists) {
		t.Fatalf("重复装机应报已有，实际: %v", err)
	}
}

// 判据 F：**同版本号而上游摘要变了** ⇒ 报漂移，不自动覆盖、也不装。
//
// 这是"上游重发过同一个 tag"的现场。归墟不能装作没看见：
// 覆盖等于悄悄换掉机主在用的文件；不覆盖又不说，等于骗人"已经装了这版"。
func TestHostDetectsDigestDrift(t *testing.T) {
	s := airsnipSpec(t)
	body := portableZip(t, map[string]string{"airsnip.exe": "MZ old"})
	own := t.TempDir()
	h := &Host{OwnRoot: own, Art: newUpstream(t, oneRelease("v1.0.0", "airsnip-v1.0.0-win-x64.zip", body)),
		Now: func() time.Time { return time.Date(2026, 12, 8, 19, 30, 0, 0, time.Local) }}
	if _, err := h.Install(s, "1.0.0", false); err != nil {
		t.Fatal(err)
	}

	body2 := portableZip(t, map[string]string{"airsnip.exe": "MZ republished"})
	h2 := &Host{OwnRoot: own, Art: newUpstream(t, oneRelease("v1.0.0", "airsnip-v1.0.0-win-x64.zip", body2))}
	_, err := h2.Install(s, "1.0.0", false)
	if !errors.Is(err, ErrDigestDrift) {
		t.Fatalf("同版本异摘要应报漂移，实际: %v", err)
	}
	if !strings.Contains(err.Error(), "裁定") {
		t.Errorf("漂移没说清要人判（红线 A4）：%v", err)
	}
	// 原落位不许被动过
	b, rerr := os.ReadFile(filepath.Join(dataroot.VersionDirIn(own, s.ID, "1.0.0"), s.Layout.Anchor))
	if rerr != nil || string(b) != "MZ old" {
		t.Errorf("报漂移却仍改动了已落位的文件：%q %v", string(b), rerr)
	}
}

// 判据 G：只有裸 exe 与清单文件的发布**不算可装**。
//
// 实测上游一条发布同时挂 zip / 裸 exe / latest.json 三份资产；
// 裸 exe 是上游自更新用的"待解压包"，选中它等于把一个非包文件当产物解。
func TestHostRejectsBareExeOnlyRelease(t *testing.T) {
	s := airsnipSpec(t)
	rels := []fakeRelease{{Tag: "v3.0.0", Assets: []fakeAsset{
		{Name: "airsnip-v3.0.0-win-x64.exe", Body: []byte("MZ"), Digest: digestOf([]byte("MZ"))},
		{Name: "latest.json", Body: []byte("{}"), Digest: digestOf([]byte("{}"))},
	}}}
	h := testHost(t, newUpstream(t, rels))

	_, err := h.Install(s, "", false)
	if err == nil {
		t.Fatal("把裸 exe 当成可装产物了")
	}
	if !strings.Contains(err.Error(), "匹配") {
		t.Errorf("错误没说清是资产闸拦的：%v", err)
	}
	noStray(t, h, s.ID)
}

// 判据 H：dry-run 只读上游，一个字节都不写。
func TestHostPlanWritesNothing(t *testing.T) {
	s := airsnipSpec(t)
	body := portableZip(t, map[string]string{"airsnip.exe": "MZ"})
	h := testHost(t, newUpstream(t, oneRelease("v1.4.0", "airsnip-v1.4.0-win-x64.zip", body)))
	plan, err := h.Install(s, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Done {
		t.Error("dry-run 却标了已装")
	}
	if !strings.EqualFold(plan.SHA256, hexOf(body)) {
		t.Errorf("计划里的摘要不对：%s vs %s", plan.SHA256, hexOf(body))
	}
	if _, err := os.Stat(dataroot.VersionsDirIn(h.OwnRoot)); !os.IsNotExist(err) {
		t.Error("dry-run 建出了 versions 目录")
	}
}

// 判据 I：选版本必须按**数值**，不是字典序（实测旧根同时有 0.9.3 与 0.14.0）。
func TestHostPicksNewestByNumber(t *testing.T) {
	s := airsnipSpec(t)
	var rels []fakeRelease
	for _, tag := range []string{"v0.9.3", "v0.10.0", "v0.14.0"} {
		body := portableZip(t, map[string]string{"airsnip.exe": "MZ " + tag})
		rels = append(rels, oneRelease(tag, fmt.Sprintf("airsnip-%s-win-x64.zip", tag), body)[0])
	}
	h := testHost(t, newUpstream(t, rels))
	plan, err := h.Install(s, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Version != "0.14.0" {
		t.Errorf("选出的最新版=%q，期望 0.14.0（字典序会选 0.9.3）", plan.Version)
	}
}

// 判据 J：指名要的版本上游没有时，必须列出可装的版本，别只说"没有"。
func TestHostMissingVersionListsOptions(t *testing.T) {
	s := airsnipSpec(t)
	body := portableZip(t, map[string]string{"airsnip.exe": "MZ"})
	h := testHost(t, newUpstream(t, oneRelease("v1.1.2", "airsnip-v1.1.2-win-x64.zip", body)))
	_, err := h.Install(s, "9.9.9", false)
	if err == nil {
		t.Fatal("上游没有这版却装成功了")
	}
	if !strings.Contains(err.Error(), "1.1.2") {
		t.Errorf("没告诉机主可装的是哪些版本：%v", err)
	}
}

// 判据 K：预发布版只要上游有可安装的包（非草稿、匹配资产、带官方摘要）就能装，
// 不再由 spec 的 Update.Channels 挡下；但"这一家的最新"仍然正式版优先 ——
// 实测用 airsnip 验这一档（openidea 的 nightly 版本号高于 0.1.58 正式版，
// 不能因此把人推去 nightly；keyviz 见其专测）。
func TestHostPrereleaseIsInstallableButStableWins(t *testing.T) {
	s := airsnipSpec(t) // 这家只声明 stable 通道，正是过去会被挡下的那一档
	body := portableZip(t, map[string]string{"airsnip.exe": "MZ"})
	pre := oneRelease("v2.0.0-beta.1", "airsnip-2.0.0-beta.1-win-x64.zip", body)
	pre[0].Pre = true

	h := &Host{OwnRoot: t.TempDir(), Art: newUpstream(t, pre)}
	p, err := h.Plan(s, "")
	if err != nil {
		t.Fatalf("只有预发布包可装时被判不可装：%v", err)
	}
	if p.Tag != "v2.0.0-beta.1" || p.Version != "2.0.0-beta.1" {
		t.Errorf("计划装成了 %+v", p)
	}
	if _, err := h.Plan(s, "2.0.0-beta.1"); err != nil {
		t.Errorf("点名装预发布版被拒：%v", err)
	}

	// 同一家还有正式版时，正式版压过高位的 beta。
	rels := append(oneRelease("v1.1.2", "airsnip-1.1.2-win-x64.zip", body), pre[0])
	h = &Host{OwnRoot: t.TempDir(), Art: newUpstream(t, rels)}
	cs, err := h.candidates(s, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(cs.list) != 2 || cs.list[0].Version != "1.1.2" || cs.list[0].Pre ||
		!cs.list[1].Pre || cs.list[1].Version != "2.0.0-beta.1" {
		t.Fatalf("候选排序没做到正式版优先：%+v", cs.list)
	}
	if v, _, err := h.Latest(s); err != nil || v != "1.1.2" {
		t.Errorf("Latest=%q, %v；期望仍是正式版 1.1.2", v, err)
	}

	// 草稿这一闸不动：既不入围，点名要它也要带拒因。
	draft := oneRelease("v3.0.0", "airsnip-3.0.0-win-x64.zip", body)
	draft[0].Draft = true
	h = &Host{OwnRoot: t.TempDir(), Art: newUpstream(t, draft)}
	if _, err := h.Plan(s, ""); err == nil {
		t.Error("草稿版被当成可装了")
	}
	if _, err := h.Plan(s, "3.0.0"); err == nil || !strings.Contains(err.Error(), "草稿") {
		t.Errorf("点名装草稿没给出拒因：%v", err)
	}
}

// 判据 L：解出来没有锚点的包不算装上（否则界面上会有一家"装了但起不来"的软件）。
func TestHostRejectsAnchorlessPackage(t *testing.T) {
	s := airsnipSpec(t)
	body := portableZip(t, map[string]string{"docs/readme.md": "只有文档"})
	h := testHost(t, newUpstream(t, oneRelease("v4.0.0", "airsnip-v4.0.0-win-x64.zip", body)))
	_, err := h.Install(s, "", false)
	if err == nil {
		t.Fatal("没有主程序的包被当成装好了")
	}
	if !strings.Contains(err.Error(), "锚点") {
		t.Errorf("错误没说清缺锚点：%v", err)
	}
	noStray(t, h, s.ID)
}

func TestHostRequiredAfterWrapperPromotion(t *testing.T) {
	for _, present := range []bool{true, false} {
		t.Run(fmt.Sprint(present), func(t *testing.T) {
			s := airsnipSpec(t)
			s.Layout.Required = []string{"bin/runtime.dll"}
			files := map[string]string{"pkg/" + s.Layout.Anchor: "MZ"}
			if present {
				files["pkg/bin/runtime.dll"] = "library"
			}
			h := testHost(t, newUpstream(t, oneRelease("v1.0.0", "airsnip-v1.0.0-win-x64.zip", portableZip(t, files))))
			plan, err := h.Install(s, "", false)
			if present {
				if err != nil {
					t.Fatal(err)
				}
				if data, err := os.ReadFile(filepath.Join(plan.To, "bin", "runtime.dll")); err != nil || string(data) != "library" {
					t.Fatalf("required file not promoted: %q, %v", data, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "bin/runtime.dll") {
				t.Fatalf("missing required file: %v", err)
			}
			noStray(t, h, s.ID)
			book, err := ledger.ReadOwnLedger(h.OwnRoot)
			if err != nil || len(book.Entries) != 0 {
				t.Fatalf("failed install changed ledger: %+v, %v", book, err)
			}
		})
	}
}

func TestRequiredRejectsNonLocalOrNonRegular(t *testing.T) {
	s := airsnipSpec(t)
	parent := t.TempDir()
	root := filepath.Join(parent, "managed")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "outside.dll")
	for _, file := range []string{outside, filepath.Join(root, s.Layout.Anchor)} {
		if err := os.WriteFile(file, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, rel string) {
		t.Helper()
		s.Layout.Required = []string{rel}
		if _, err := AnchorPath(root, s); err == nil {
			t.Fatalf("unsafe required file accepted: %q", rel)
		}
	}
	for _, rel := range []string{"", "dir", "../outside.dll", outside, "dir/../" + s.Layout.Anchor} {
		check(t, rel)
	}
	for _, tc := range []struct{ link, target, required string }{
		{"alias", outside, "alias"}, {"linked-dir", parent, "linked-dir/outside.dll"},
	} {
		t.Run(tc.link, func(t *testing.T) {
			if err := os.Symlink(tc.target, filepath.Join(root, tc.link)); err != nil {
				t.Skipf("cannot create symlink: %v", err)
			}
			check(t, tc.required)
		})
	}
}
