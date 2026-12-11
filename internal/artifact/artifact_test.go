package artifact

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 本包的判据集中在**四件事**上：摘要解析、资产挑选（含改名漂移召回）、
// 候选过滤（无摘要不入围）、下载双核（摘要不符 / 尺寸超限）。
// 每一件都是"错了就会装进坏东西"的位置，所以每条都要突变验证。

func sumOf(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// --- 摘要解析 ---

func TestParseDigest(t *testing.T) {
	h := strings.Repeat("ab", 32)
	got, err := ParseDigest("sha256:" + h)
	if err != nil || got != h {
		t.Fatalf("合法摘要没解析出来: %q %v", got, err)
	}
	// 大小写与前后空白要能吃掉（实测 API 一律小写，但镜像/人工数据不保证）
	if _, err := ParseDigest("  SHA256:" + strings.ToUpper(h) + " "); err != nil {
		t.Errorf("大小写/空白没归一: %v", err)
	}
	for _, bad := range []string{"", "   ", "b3d2", "md5:" + h, "sha256:zz" + h[6:]} {
		if _, err := ParseDigest(bad); err == nil {
			t.Errorf("坏摘要被放过了: %q", bad)
		}
	}
	// 长度不足 64 必须判成"没有摘要"，不能当摘要用
	_, err = ParseDigest("sha256:abc")
	if err == nil || !errors.Is(err, ErrNoDigest) && !strings.Contains(err.Error(), "长度") {
		t.Errorf("短摘要的报错不明确: %v", err)
	}
}

// --- 匹配式 ---

func TestMatch(t *testing.T) {
	ok, err := Match("airsnip-*-win-x64.zip", "AirSnip-V1.1.2-Win-X64.ZIP")
	if err != nil || !ok {
		t.Errorf("大小写不敏感的匹配失败了: %v %v", ok, err)
	}
	for _, tc := range []struct {
		p, n string
		want bool
	}{
		{"a-*-b.zip", "a-1-b.zip", true},
		{"a-*-b.zip", "a--b.zip", true},
		{"*.zip", "anything.zip", true},
		{"*.zip", "anything.exe", false},
		{"a-*-*-c.zip", "a-1-2-c.zip", true},
		{"a-b.zip", "a-b.zip", true},
		{"a-b.zip", "axb.zip", false},
	} {
		got, err := Match(tc.p, tc.n)
		if err != nil {
			t.Fatalf("%q/%q 报错: %v", tc.p, tc.n, err)
		}
		if got != tc.want {
			t.Errorf("Match(%q,%q)=%v，期望 %v", tc.p, tc.n, got, tc.want)
		}
	}
}

// --- 资产挑选：两级召回 ---

func TestPickForRecoversRenamedPrefix(t *testing.T) {
	// 实测坑：上游早期版本资产前缀是**项目原名**，改名后才是现名。
	// 只按现名精确匹配，历史版本会整列消失（想回退就没得选）。
	assets := []Asset{
		{Name: "oldname-v0.5.0-win-x64.zip", Size: 10, URL: "http://x/a.zip"},
		{Name: "oldname-v0.5.0-win-x64.exe", Size: 20, URL: "http://x/b.exe"},
	}
	got, err := PickFor(assets, "newname-*-win-x64.zip", "v0.5.0")
	if err != nil {
		t.Fatalf("前缀漂移的旧版本没召回: %v", err)
	}
	if got.Name != "oldname-v0.5.0-win-x64.zip" {
		t.Errorf("召回了 %s，期望 zip 那一档", got.Name)
	}
}

func TestPickForNeverPicksBareExe(t *testing.T) {
	// 同一条发布并挂 zip / 裸 exe / latest.json，必须挑 zip。
	assets := []Asset{
		{Name: "x-v1.0.0-win-x64.exe", Size: 20, URL: "http://x/b.exe"},
		{Name: "latest.json", Size: 1, URL: "http://x/l.json"},
		{Name: "x-v1.0.0-win-x64.zip", Size: 10, URL: "http://x/a.zip"},
	}
	got, err := PickFor(assets, "x-*-win-x64.zip", "v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(got.Name, ".zip") {
		t.Errorf("挑中了 %s —— 裸 exe 是待解压包，选中它落位链就废了", got.Name)
	}
	// 只有裸 exe 时**没有候选**，而不是退而求其次
	if _, err := PickFor(assets[:1], "x-*-win-x64.zip", "v1.0.0"); err == nil {
		t.Error("没有 zip 却挑出了资产")
	}
}

func TestPickForRejectsURLlessAsset(t *testing.T) {
	if _, err := PickFor([]Asset{{Name: "x-v1-win-x64.zip"}}, "x-*-win-x64.zip", "v1"); err == nil {
		t.Error("没有下载地址的资产不该被挑中（下不动）")
	}
}

// --- 候选过滤 ---

func TestCandidatesFilters(t *testing.T) {
	rel := []Release{
		{TagName: "v1.0.0", Draft: true, Assets: []Asset{zipAsset("p-v1.0.0-win-x64.zip", true)}},
		{TagName: "v1.1.0", Assets: []Asset{zipAsset("p-v1.1.0-win-x64.zip", true)}},
		{TagName: "v2.0.0-beta", Prerelease: true, Assets: []Asset{zipAsset("p-v2.0.0-beta-win-x64.zip", true)}},
		{TagName: "v1.2.0", Assets: []Asset{zipAsset("p-v1.2.0-win-x64.zip", false)}}, // 无摘要
		{TagName: "v1.3.0", Assets: []Asset{{Name: "p-v1.3.0-win-x64.exe", URL: "u", Digest: "sha256:" + strings.Repeat("a", 64)}}},
	}
	got := Candidates(rel, "p-*-win-x64.zip", false)
	var names []string
	for _, c := range got {
		names = append(names, c.Version)
	}
	joined := strings.Join(names, ",")
	if strings.Contains(joined, "1.0.0") {
		t.Errorf("draft 入围了：%s", joined)
	}
	if strings.Contains(joined, "2.0.0") {
		t.Errorf("预发布在 stable 档下入围了：%s", joined)
	}
	if strings.Contains(joined, "1.2.0") {
		t.Errorf("无官方摘要的 release 入围了（无摘要不装）：%s", joined)
	}
	if strings.Contains(joined, "1.3.0") {
		t.Errorf("只有裸 exe 的 release 入围了：%s", joined)
	}
	if len(got) != 1 || got[0].Version != "1.1.0" {
		t.Errorf("候选=%v，期望只剩 1.1.0", names)
	}
	// 开了预发布通道才该出现 beta
	withPre := Candidates(rel, "p-*-win-x64.zip", true)
	found := false
	for _, c := range withPre {
		if c.Version == "2.0.0-beta" {
			found = true
		}
	}
	if !found {
		t.Error("allowPre=true 时预发布版应入围")
	}
}

func zipAsset(name string, withDigest bool) Asset {
	a := Asset{Name: name, Size: 100, URL: "http://x/" + name}
	if withDigest {
		a.Digest = "sha256:" + strings.Repeat("c", 64)
	}
	return a
}

// --- 下载双核 ---

func TestFetchVerifiesDigest(t *testing.T) {
	body := []byte(strings.Repeat("payload-", 100))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	dst := filepath.Join(t.TempDir(), "dl", "x.zip")
	c := &Client{Mirrors: []string{""}, FetchTimeout: 10 * time.Second}
	a := Asset{Name: "x.zip", Size: int64(len(body)), URL: srv.URL + "/x.zip",
		Digest: "sha256:" + sumOf(body)}
	got, err := c.Fetch(a, sumOf(body), dst)
	if err != nil {
		t.Fatalf("正常下载被拒: %v", err)
	}
	if got.Bytes != int64(len(body)) || !strings.EqualFold(got.SHA256, sumOf(body)) {
		t.Errorf("读数不对：%+v", got)
	}
	if st, serr := os.Stat(dst); serr != nil || st.Size() != int64(len(body)) {
		t.Errorf("落盘文件不对：%v", serr)
	}
}

func TestFetchRejectsTamperedBytes(t *testing.T) {
	body := []byte("真实的包")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	dst := filepath.Join(t.TempDir(), "x.zip")
	c := &Client{Mirrors: []string{""}, FetchTimeout: 10 * time.Second}
	a := Asset{Name: "x.zip", Size: int64(len(body)), URL: srv.URL + "/x.zip",
		Digest: "sha256:" + strings.Repeat("f", 64)}
	_, err := c.Fetch(a, strings.Repeat("f", 64), dst)
	if !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("摘要不符没判出来: %v", err)
	}
	if _, serr := os.Stat(dst); !os.IsNotExist(serr) {
		t.Error("摘要不符的文件还留在盘上（必须就地删除，红线 B2）")
	}
}

func TestFetchStopsOversizedStream(t *testing.T) {
	// 上游（或某个镜像）声明 10 字节却吐出 1 MB —— 必须在写满盘之前断掉
	body := []byte(strings.Repeat("x", 1<<20))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	dst := filepath.Join(t.TempDir(), "big.zip")
	c := &Client{Mirrors: []string{""}, FetchTimeout: 10 * time.Second}
	a := Asset{Name: "big.zip", Size: 10, URL: srv.URL + "/big.zip",
		Digest: "sha256:" + sumOf(body)}
	_, err := c.Fetch(a, sumOf(body), dst)
	if err == nil {
		t.Fatal("超尺寸流被当正常收下")
	}
	if !strings.Contains(err.Error(), "超过上游声明") {
		t.Errorf("错误没说清是尺寸闸拦的：%v", err)
	}
	if _, serr := os.Stat(dst); !os.IsNotExist(serr) {
		t.Error("超限的半成品留在盘上")
	}
}

func TestFetchNeedsDigest(t *testing.T) {
	c := &Client{Mirrors: []string{""}}
	_, err := c.Fetch(Asset{Name: "x.zip", URL: "http://127.0.0.1:0/x"}, "", filepath.Join(t.TempDir(), "x"))
	if !errors.Is(err, ErrNoDigest) {
		t.Errorf("没给期望摘要还允许下载（那就是无校验安装）：%v", err)
	}
}

// --- 镜像：坏源要能回退到好源，且每个源都过同一道摘要闸 ---

func TestFetchFallsBackThroughMirrors(t *testing.T) {
	body := []byte("the only right bytes")
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(body)
	}))
	t.Cleanup(good.Close)

	a := Asset{Name: "x.zip", Size: int64(len(body)), URL: good.URL + "/x.zip",
		Digest: "sha256:" + sumOf(body)}
	dst := filepath.Join(t.TempDir(), "x.zip")

	// 只有坏源 ⇒ 如实失败
	broken := &Client{Mirrors: []string{"https://this-host-does-not-exist.invalid/"},
		FetchTimeout: 10 * time.Second}
	if _, err := broken.Fetch(a, sumOf(body), dst); err == nil {
		t.Fatal("唯一的源是坏的，竟然报成功")
	} else if !strings.Contains(err.Error(), "试过 1 个源") {
		t.Errorf("失败却没说试过几个源（人无法判断是不是镜像全挂了）：%v", err)
	}

	// 坏源在前、直连在后 ⇒ 回退成功，且摘要仍是判卷标准
	mixed := &Client{Mirrors: []string{"https://this-host-does-not-exist.invalid/", ""},
		FetchTimeout: 10 * time.Second}
	got, err := mixed.Fetch(a, sumOf(body), dst)
	if err != nil {
		t.Fatalf("回退到好源没成功: %v", err)
	}
	if got.Bytes != int64(len(body)) {
		t.Errorf("回退后读数不对：%+v", got)
	}
}

// --- 清单缓存：降级必须让调用方看得见 ---

func TestReleasesCacheStaleFlag(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits > 1 {
			http.Error(w, "限流", http.StatusForbidden) // 第二次起上游翻脸
			return
		}
		json.NewEncoder(w).Encode([]Release{{TagName: "v1.0.0", Assets: []Asset{
			zipAsset("p-v1.0.0-win-x64.zip", true)}}})
	}))
	t.Cleanup(srv.Close)
	c := &Client{APIBaseURL: srv.URL, Mirrors: []string{""}, ListTimeout: 5 * time.Second,
		CacheTTL: time.Hour}

	rel, stale, err := c.Releases("o", "r")
	if err != nil || stale || len(rel) != 1 {
		t.Fatalf("首读不对: %d %v %v", len(rel), stale, err)
	}
	// TTL 内第二次读必须命中缓存（不再打上游）
	rel2, stale2, err := c.Releases("o", "r")
	if err != nil || stale2 || hits != 1 {
		t.Fatalf("缓存没生效: hits=%d stale=%v err=%v", hits, stale2, err)
	}
	if len(rel2) != 1 || rel2[0].TagName != "v1.0.0" {
		t.Errorf("缓存数据不对：%+v", rel2)
	}
	// 过期 + 上游失败 ⇒ 降级给旧数据，但 **fromCache 必须为真**（红线 E1）
	c.CacheTTL = time.Nanosecond
	time.Sleep(2 * time.Millisecond)
	rel3, stale3, err := c.Releases("o", "r")
	if err != nil {
		t.Fatalf("有缓存时网络失败不该报错: %v", err)
	}
	if !stale3 {
		t.Error("降级返回旧缓存却没标记 fromCache —— 把十分钟前的清单说成当前状态")
	}
	if len(rel3) != 1 {
		t.Errorf("降级数据丢了: %d", len(rel3))
	}
}

func TestReleasesNoCacheNoSilentEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	c := &Client{APIBaseURL: srv.URL, Mirrors: []string{""}, ListTimeout: 5 * time.Second}
	_, _, err := c.Releases("o", "r")
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("上游 404 必须报错并带上状态码，实际: %v", err)
	}
}

func TestReleasesCacheIsScopedToRepository(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/one/shared/releases":
			json.NewEncoder(w).Encode([]Release{{TagName: "v1.0.0"}})
		case "/repos/two/shared/releases":
			json.NewEncoder(w).Encode([]Release{{TagName: "v2.0.0"}})
		default:
			http.Error(w, "no source", http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := &Client{APIBaseURL: srv.URL, CacheTTL: time.Hour}
	for _, tc := range []struct{ owner, tag string }{
		{"one", "v1.0.0"}, {"two", "v2.0.0"}, {"one", "v1.0.0"},
	} {
		rows, stale, err := c.Releases(tc.owner, "shared")
		if err != nil || stale || len(rows) != 1 || rows[0].TagName != tc.tag {
			t.Fatalf("%s/shared: %+v, stale=%v, err=%v; want %s", tc.owner, rows, stale, err, tc.tag)
		}
	}
	c.CacheTTL = 0
	if rows, stale, err := c.Releases("three", "shared"); err == nil || stale || len(rows) != 0 {
		t.Fatalf("failed request borrowed another repository's cache: %+v, %v, %v", rows, stale, err)
	}
}

func TestHashFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.bin")
	body := []byte("hello")
	if err := os.WriteFile(p, body, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := HashFile(p)
	if err != nil || got != sumOf(body) {
		t.Errorf("自哈希算错: %q %v", got, err)
	}
	if _, err := HashFile(p + ".不存在"); err == nil {
		t.Error("文件不存在却算出了哈希")
	}
}
