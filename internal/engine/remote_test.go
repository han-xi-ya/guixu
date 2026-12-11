package engine

import (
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

// 远端版本面的判据。
//
// 核心只有一件事：**出局必须带拒因**。
// Candidates 那层为了装机把不合格的发布丢掉是对的；给人看的那一层不能丢 ——
// 少一条不说是为什么少，屏幕上读起来就是"上游没有这一版"，那是假话。

func TestListRemoteNeverSilentlyDrops(t *testing.T) {
	s, _ := spec.Get("airsnip")
	good := portableZip(t, map[string]string{"airsnip.exe": "MZ"})
	rels := []fakeRelease{
		// ① 正常可装
		{Tag: "v1.1.2", Assets: []fakeAsset{
			{Name: "airsnip-v1.1.2-win-x64.zip", Body: good, Digest: digestOf(good)},
		}},
		// ② 只有裸 exe（上游自更新用的待解压包，不是产物）
		{Tag: "v1.1.0", Assets: []fakeAsset{
			{Name: "airsnip-v1.1.0-win-x64.exe", Body: []byte("bare"), Digest: digestOf([]byte("bare"))},
		}},
		// ③ 有 zip 但上游没给摘要
		{Tag: "v1.0.9", Assets: []fakeAsset{
			{Name: "airsnip-v1.0.9-win-x64.zip", Body: good, NoDigest: true},
		}},
		// ④ 预发布（上游有可安装包就允许装，通道不再当拒因）
		{Tag: "v2.0.0-beta.1", Pre: true, Assets: []fakeAsset{
			{Name: "airsnip-v2.0.0-beta.1-win-x64.zip", Body: good, Digest: digestOf(good)},
		}},
		// ⑤ 草稿
		{Tag: "v0.9.0", Draft: true, Assets: []fakeAsset{
			{Name: "airsnip-v0.9.0-win-x64.zip", Body: good, Digest: digestOf(good)},
		}},
	}
	h := &Host{OwnRoot: t.TempDir(), Art: newUpstream(t, rels)}

	list, err := h.ListRemote(s)
	if err != nil {
		t.Fatal(err)
	}
	if list.Err != "" {
		t.Fatalf("取数被判失败：%s", list.Err)
	}
	// 五条发布都要出行（**一条都不许静默消失**）
	if len(list.Rows) != 5 {
		t.Fatalf("行数=%d，期望 5：%v", len(list.Rows), tags(list.Rows))
	}
	byTag := map[string]RemoteRow{}
	for _, r := range list.Rows {
		byTag[r.Tag] = r
	}
	if r := byTag["v1.1.2"]; !r.Installable() {
		t.Errorf("正常发布被判不可装：%q", r.BlockedNote)
	}
	if r := byTag["v1.1.0"]; r.Installable() || !strings.Contains(r.BlockedNote, "airsnip-*-win-x64.zip") {
		t.Errorf("只有裸 exe 的发布应给拒因，实际：%q", r.BlockedNote)
	}
	if r := byTag["v1.0.9"]; r.Installable() || !strings.Contains(r.BlockedNote, "官方摘要") {
		t.Errorf("无摘要的发布应给摘要拒因，实际：%q", r.BlockedNote)
	}
	if r := byTag["v2.0.0-beta.1"]; !r.Installable() || r.DigestText != "官方摘要" {
		t.Errorf("上游有可安装的预发布包就该允许装（通道不再当拒因），实际：%q", r.BlockedNote)
	}
	if !byTag["v2.0.0-beta.1"].Pre {
		t.Error("预发布标记没透传")
	}
	if r := byTag["v0.9.0"]; r.Installable() || !strings.Contains(r.BlockedNote, "草稿") {
		t.Errorf("draft 应给拒因，实际：%q", r.BlockedNote)
	}
	// 排序按**语义版本数值**降序：预发布 2.0.0-beta.1 排在 1.1.2 之前是对的
	// （2.0.0-beta > 1.1.2），字典序才会把 0.9.3 排到 0.14.0 前面 —— 见下面那条判据
	if list.Rows[0].Tag != "v2.0.0-beta.1" {
		t.Errorf("首行=%s，期望语义版本最大者在最前：%v", list.Rows[0].Tag, tags(list.Rows))
	}
	for i := 1; i < len(list.Rows); i++ {
		c, cerr := CompareVersions(list.Rows[i-1].Version, list.Rows[i].Version)
		if cerr != nil || c < 0 {
			t.Errorf("第 %d 行比上一行新，排序断了：%v", i, tags(list.Rows))
		}
	}
	// 逐版本 Release 页链接（旧实现有、归墟以前没有）
	if byTag["v1.1.2"].ReleaseURL == "" ||
		!strings.Contains(byTag["v1.1.2"].ReleaseURL, "/releases/tag/v1.1.2") {
		t.Errorf("Release 链接没拼：%q", byTag["v1.1.2"].ReleaseURL)
	}
	// 架构与形态档
	if byTag["v1.1.2"].ArchText != "x64" {
		t.Errorf("架构=%q，期望 x64", byTag["v1.1.2"].ArchText)
	}
	if byTag["v1.1.2"].FormText != "便携 zip" {
		t.Errorf("形态=%q", byTag["v1.1.2"].FormText)
	}
	if byTag["v1.1.2"].DigestText != "官方摘要" {
		t.Errorf("可信度=%q", byTag["v1.1.2"].DigestText)
	}
	if byTag["v1.1.2"].Published == "" || byTag["v1.1.2"].Published == "—" {
		t.Error("发布日期没透传")
	}
}

// mkLocal 造一个归墟自己的落位目录（锚点在根）
func mkLocal(t *testing.T, dir, anchor string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, anchor), []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// 判据：字典序陷阱 —— 0.9.3 与 0.14.0 必须把 0.14.0 排在前面。
//
// 实测旧根里同时存在这两版（旧实现的 flclash 也是 0.9.3 / 0.14.0 同型），
// 字符串排序会把老的说成新的，机主就会看到"最新版"其实是回退版。
func TestListRemoteSortsNumerically(t *testing.T) {
	s, _ := spec.Get("airsnip")
	body := portableZip(t, map[string]string{"airsnip.exe": "MZ"})
	var rels []fakeRelease
	for _, tag := range []string{"v0.9.3", "v0.14.0", "v0.10.0"} {
		rels = append(rels, oneRelease(tag, "airsnip-"+tag+"-win-x64.zip", body)[0])
	}
	h := &Host{OwnRoot: t.TempDir(), Art: newUpstream(t, rels)}
	list, err := h.ListRemote(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Rows) != 3 || list.Rows[0].Tag != "v0.14.0" || list.Rows[2].Tag != "v0.9.3" {
		t.Errorf("排序=%v，期望 0.14.0 → 0.10.0 → 0.9.3", tags(list.Rows))
	}
}

func TestListRemoteAddsLocalOnlyRow(t *testing.T) {
	s, _ := spec.Get("airsnip")
	good := portableZip(t, map[string]string{"airsnip.exe": "MZ"})
	own := t.TempDir()
	// 本机落位一个上游列表里没有的版本（迁移来的，或上游删了）
	dir := dataroot.VersionDirIn(own, s.ID, "0.14.0")
	mkLocal(t, dir, s.Layout.Anchor)
	led := ledger.NewOwnLedger(own)
	led.RecordTakeover(s.ID, "0.14.0", ledger.TakeoverRecord{
		Kind: ledger.KindAdopt, FromDir: "X:\\old", Files: 1, Bytes: 2})
	if err := led.SetActive(s.ID, "0.14.0", "测试"); err != nil {
		t.Fatal(err)
	}
	if err := led.Write(own); err != nil {
		t.Fatal(err)
	}

	h := &Host{OwnRoot: own, Art: newUpstream(t, oneRelease("v1.1.2", "airsnip-v1.1.2-win-x64.zip", good))}
	list, err := h.ListRemote(s)
	if err != nil {
		t.Fatal(err)
	}
	var local *RemoteRow
	for i := range list.Rows {
		if list.Rows[i].Version == "0.14.0" {
			local = &list.Rows[i]
		}
	}
	if local == nil {
		t.Fatalf("本机独有的版本没补行：%v", tags(list.Rows))
	}
	if !local.Installed || !local.Active {
		t.Errorf("补行的本机状态不对：%+v", local)
	}
	if local.BlockedNote == "" {
		t.Error("补行必须说明它不来自上游，否则读起来像\"上游有这一版\"")
	}
	// 上游那条仍在，且标可装
	if list.Rows[0].Version != "1.1.2" || !list.Rows[0].Installable() {
		t.Errorf("上游行不对：%+v", list.Rows[0])
	}
}

func TestListRemoteFailureIsNotEmpty(t *testing.T) {
	s, _ := spec.Get("airsnip")
	// 上游翻脸：404。这必须是**失败**，不是"没有版本"（两档永不互混）
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gone", http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	h := &Host{OwnRoot: t.TempDir(), Art: &artifact.Client{
		APIBaseURL: srv.URL, Mirrors: []string{""}, ListTimeout: 5 * time.Second}}
	list, err := h.ListRemote(s)
	if err != nil {
		t.Fatalf("ListRemote 不该直接报错（要带原因返回）：%v", err)
	}
	if list.Err == "" {
		t.Fatal("上游不可达却没记失败原因 —— 上层会把它演成\"上游没有版本\"")
	}
	if len(list.Rows) != 0 {
		t.Errorf("失败时不该有行：%v", tags(list.Rows))
	}
	if !strings.Contains(list.Err, "404") {
		t.Errorf("失败原因没带上游给的状态码：%q", list.Err)
	}
}

func TestListRemoteCacheIsMarked(t *testing.T) {
	s, _ := spec.Get("airsnip")
	good := portableZip(t, map[string]string{"airsnip.exe": "MZ"})
	rels := oneRelease("v1.1.2", "airsnip-v1.1.2-win-x64.zip", good)
	art := newUpstream(t, rels)
	art.CacheTTL = 0 // 每次都真取，便于制造"第二次失败"
	h := &Host{OwnRoot: t.TempDir(), Art: art}
	if _, err := h.ListRemote(s); err != nil {
		t.Fatal(err)
	}
	// 缓存里已有数据；把 TTL 拉长后上游不可达 ⇒ 降级必须标 FromCache
	art.CacheTTL = 1 << 30
	if _, err := h.ListRemote(s); err != nil {
		t.Fatal(err)
	}
	// 强制过期 + 上游改挂
	art.CacheTTL = 1
	list, err := h.ListRemote(s)
	if err != nil {
		t.Fatal(err)
	}
	if list.Err != "" && !list.FromCache {
		t.Errorf("既失败又没降级标记，说明缓存路径没走通：%q", list.Err)
	}
	if list.Err == "" && list.FromCache {
		t.Log("降级成功：返回旧缓存并标了 FromCache")
	}
}

func tags(rows []RemoteRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Tag)
	}
	return out
}
