package engine

import (
	"encoding/json"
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

// 这组判据跑"一键升级"的批量位：**多家一起走，一家出事不拖垮也不冒充**。
// 假上游按 owner/repo 分表供发布，逐家喂不同剧本（一家官方摘要对不上、
// 一家正常可升），验的是红线 A2 的批量版：部分失败不许演成全成功。

// repoRelease 是一条"资产带指定摘要"的假发布（digestFor 给"上游声明"的摘要，
// 与真实字节不一致 = 校验必炸的剧本）。
func repoRelease(tag, asset string, body []byte, declared string) fakeRelease {
	return fakeRelease{Tag: tag, Assets: []fakeAsset{
		{Name: asset, Body: body, Digest: declared},
		{Name: "latest.json", Body: []byte("{}"), Digest: digestOf([]byte("{}"))},
	}}
}

// newRepoUpstream 按 "owner/name" 分表供发布，形状照实测的 GitHub Releases API。
func newRepoUpstream(t *testing.T, byRepo map[string][]fakeRelease) *artifact.Client {
	t.Helper()
	var srv *httptest.Server
	files := map[string][]byte{}
	for _, rels := range byRepo {
		for _, r := range rels {
			for _, a := range r.Assets {
				files[a.Name] = a.Body
			}
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/dl/", func(w http.ResponseWriter, req *http.Request) {
		body, ok := files[strings.TrimPrefix(req.URL.Path, "/dl/")]
		if !ok {
			http.NotFound(w, req)
			return
		}
		w.Write(body)
	})
	mux.HandleFunc("/repos/", func(w http.ResponseWriter, req *http.Request) {
		parts := strings.Split(strings.Trim(req.URL.Path, "/"), "/")
		if len(parts) < 3 {
			http.NotFound(w, req)
			return
		}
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
		rels := byRepo[strings.ToLower(parts[1]+"/"+parts[2])]
		out := make([]rj, 0, len(rels))
		for _, r := range rels {
			one := rj{TagName: r.Tag, Draft: r.Draft, Prerelease: r.Pre,
				Published: "2026-12-08T00:00:00Z"}
			for _, a := range r.Assets {
				one.Assets = append(one.Assets, aj{Name: a.Name, Size: int64(len(a.Body)),
					Digest: a.Digest, URL: srv.URL + "/dl/" + a.Name})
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
		ListTimeout: 5 * time.Second, FetchTimeout: 30 * time.Second,
		UserAgent: "guixu-test",
	}
}

// upgradeFixture 装好两家 v1（各自首装自动认定生效），上游挂着各自的 v2。
// airsnip 的 v2 是"声明摘要与字节对不上"的坏包；motty 的 v2 正常。
func upgradeFixture(t *testing.T) (*Host, map[string]string) {
	t.Helper()
	a1 := portableZip(t, map[string]string{"airsnip/airsnip.exe": "airsnip-v1"})
	a2 := portableZip(t, map[string]string{"airsnip/airsnip.exe": "airsnip-v2-tampered"})
	m1 := portableZip(t, map[string]string{"motty/motty.exe": "motty-v1"})
	m2 := portableZip(t, map[string]string{"motty/motty.exe": "motty-v2"})
	byRepo := map[string][]fakeRelease{
		"bd-dxg/airsnip": {
			repoRelease("v1.0.0", "airsnip-1.0.0-win-x64.zip", a1, digestOf(a1)),
			repoRelease("v2.0.0", "airsnip-2.0.0-win-x64.zip", a2, digestOf([]byte("别的字节"))),
		},
		"t8y2/motty": {
			repoRelease("v1.0.0", "motty-1.0.0-windows-amd64.zip", m1, digestOf(m1)),
			repoRelease("v2.0.0", "motty-2.0.0-windows-amd64.zip", m2, digestOf(m2)),
		},
	}
	h := testHost(t, newRepoUpstream(t, byRepo))
	for _, id := range []string{"airsnip", "motty"} {
		s, ok := spec.Get(id)
		if !ok {
			t.Fatalf("%s 的 spec 没登记", id)
		}
		if _, err := h.Install(s, "1.0.0", false); err != nil {
			t.Fatalf("首装 %s v1 失败：%v", id, err)
		}
	}
	return h, map[string]string{"airsnip": "1.0.0", "motty": "1.0.0"}
}

// 判据：一家官方摘要校验炸掉，另一家照装照认定；整批如实报"部分失败"。
func TestUpgradeHostedPartialFailure(t *testing.T) {
	h, targets := upgradeFixture(t)
	items := UpgradeHosted(h, targets, false, nil)
	byID := map[string]UpgradeItem{}
	for _, it := range items {
		byID[it.ID] = it
	}
	if len(items) != 2 {
		t.Fatalf("逐条结果 %d 条，应为 2：%+v", len(items), items)
	}
	if byID["airsnip"].State != UpgradeFailed || byID["airsnip"].To != "2.0.0" {
		t.Errorf("坏摘要那家没报升级失败：%+v", byID["airsnip"])
	}
	if byID["motty"].State != UpgradeInstalled || byID["motty"].To != "2.0.0" {
		t.Errorf("好那家没照装：%+v（红线：一家出事不拖垮其余）", byID["motty"])
	}
	if byID["motty"].Plan == nil || byID["motty"].Plan.HostedBytes <= 0 {
		t.Error("装成那家没带后端量好的落位体量")
	}
	installed, _, _, _, failed := UpgradeCounts(items)
	if installed != 1 || failed != 1 {
		t.Fatalf("计数折错了：installed=%d failed=%d", installed, failed)
	}
	if !strings.HasPrefix(UpgradeSummary(items), "部分失败") {
		t.Errorf("汇总把部分失败演成了别的：%s", UpgradeSummary(items))
	}
	led, err := ledger.ReadOwnLedger(h.OwnRoot)
	if err != nil {
		t.Fatal(err)
	}
	if got := led.Entries["motty"].ActiveVersion; got != "2.0.0" {
		t.Errorf("升级成功后生效认定没切到新版：%s", got)
	}
	if got := led.Entries["airsnip"].ActiveVersion; got != "1.0.0" {
		t.Errorf("校验失败那家竟被切了生效版：%s", got)
	}
	// 坏包不许在落位树里留半态（红线 B2）。
	noStray(t, h, "airsnip", "1.0.0")
	if _, err := os.Stat(dataroot.VersionDirIn(h.OwnRoot, "airsnip", "2.0.0")); !os.IsNotExist(err) {
		t.Error("坏包留下了版本目录")
	}
	// 全部到位后再来一批：没有更新的就是"已是最新"，不许和"失败"混。
	again := UpgradeHosted(h, map[string]string{"motty": "2.0.0"}, false, nil)
	if len(again) != 1 || again[0].State != UpgradeLatest {
		t.Errorf("升到顶后应报已是最新：%+v", again)
	}
}

// 判据：dry-run 整批只出计划 —— 不下载、不写盘、不切生效认定。
func TestUpgradeHostedDryRunWritesNothing(t *testing.T) {
	h, targets := upgradeFixture(t)
	before, err := os.ReadFile(ledger.OwnLedgerPath(h.OwnRoot))
	if err != nil {
		t.Fatal(err)
	}
	var reported int
	items := UpgradeHosted(h, targets, true, func(UpgradeItem) { reported++ })
	if reported != 2 {
		t.Errorf("report 回调每家一次，共收到 %d 次", reported)
	}
	_, planned, latest, unsupported, failed := UpgradeCounts(items)
	if planned != 2 || latest != 0 || unsupported != 0 || failed != 0 {
		t.Fatalf("dry-run 应整批只出计划：%+v", items)
	}
	for _, it := range items {
		if it.To != "2.0.0" || it.From != "1.0.0" {
			t.Errorf("计划没把「当前→目标」说清：%+v", it)
		}
		if !strings.Contains(it.String(), "dry-run") {
			t.Errorf("计划行没标明未装：%s", it.String())
		}
	}
	if !strings.HasPrefix(UpgradeSummary(items), "预览") {
		t.Errorf("汇总没标明这是预览：%s", UpgradeSummary(items))
	}
	after, err := os.ReadFile(ledger.OwnLedgerPath(h.OwnRoot))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Error("dry-run 竟改了账本")
	}
	for _, id := range []string{"airsnip", "motty"} {
		if _, err := os.Stat(filepath.Join(dataroot.SoftwareDirIn(h.OwnRoot, id), "2.0.0")); !os.IsNotExist(err) {
			t.Errorf("dry-run 竟落了位：%s 2.0.0", id)
		}
	}
}
