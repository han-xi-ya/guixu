package artifact

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// 限流止血的三件套：token（只上官方路径）、ETag 条件请求（304 零配额）、
// 磁盘缓存（跨重启复用）。每条都对应一个会说谎的坏形态，都要突变验证。

func releasesBody(tag string) []Release {
	return []Release{{TagName: tag, Assets: []Asset{
		zipAsset("p-"+tag+"-win-x64.zip", true)}}}
}

func TestNewTokenFromEnv(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", " ghp_test123 ")
	if got := New().Token; got != "ghp_test123" {
		t.Fatalf("New() 没从环境变量收 token: %q", got)
	}
	t.Setenv("GITHUB_TOKEN", "")
	if got := New().Token; got != "" {
		t.Fatalf("空环境变量应得空 token: %q", got)
	}
}

// TestTokenOnlyOnOfficialAPI 钉住密钥红线：token 只随官方 API 路径出去，
// 镜像/预览基址永远见不到它。
func TestTokenOnlyOnOfficialAPI(t *testing.T) {
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		json.NewEncoder(w).Encode(releasesBody("v1.0.0"))
	}))
	defer srv.Close()

	c := &Client{APIBaseURL: srv.URL, Token: "s3cret", CacheTTL: time.Hour, ListTimeout: 5 * time.Second}
	if _, _, err := c.RefreshReleases("o", "r"); err != nil {
		t.Fatal(err)
	}
	if len(auth) != 1 || auth[0] != "Bearer s3cret" {
		t.Fatalf("官方路径没带 Authorization: %q", auth)
	}

	c.PreviewBases = []string{srv.URL}
	if _, _, err := c.PreviewReleases("o", "r"); err != nil {
		t.Fatal(err)
	}
	if auth[len(auth)-1] != "" {
		t.Errorf("token 泄漏给了镜像/预览基址: %q", auth[len(auth)-1])
	}
}

// TestETagReusesCacheOn304：清单没变时上游答 304 —— 复用缓存行、不重传正文，
// 且因为官方刚刚盖章"没变"，这不算降级，fromCache 必须为假。
func TestETagReusesCacheOn304(t *testing.T) {
	const etag = `W/"abc123"`
	var fullBody, notMod int
	var seenINM string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("If-None-Match"); got != "" {
			seenINM = got
			if got == etag {
				notMod++
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		fullBody++
		w.Header().Set("ETag", etag)
		json.NewEncoder(w).Encode(releasesBody("v1.0.0"))
	}))
	defer srv.Close()

	c := &Client{APIBaseURL: srv.URL, CacheTTL: time.Nanosecond, ListTimeout: 5 * time.Second}
	rows, stale, err := c.Releases("o", "r")
	if err != nil || stale || len(rows) != 1 {
		t.Fatalf("首读: rows=%d stale=%v err=%v", len(rows), stale, err)
	}
	time.Sleep(2 * time.Millisecond)
	rows2, stale2, err := c.Releases("o", "r")
	if err != nil {
		t.Fatalf("304 不该报错: %v", err)
	}
	if stale2 {
		t.Error("304 是上游确认过的当前状态，不该标 fromCache")
	}
	if len(rows2) != 1 || rows2[0].TagName != "v1.0.0" {
		t.Errorf("304 后没复用缓存行: %+v", rows2)
	}
	if seenINM != etag {
		t.Fatalf("没发 If-None-Match: %q", seenINM)
	}
	if fullBody != 1 || notMod != 1 {
		t.Errorf("重复刷新一口气拉了全量: full=%d notMod=%d", fullBody, notMod)
	}
}

// TestDiskCacheSurvivesRestart：新 Client 实例（= 进程重启）从
// <cacheFile> 接回清单与 ETag —— TTL 内零请求，过期后走 304 而不是全量。
func TestDiskCacheSurvivesRestart(t *testing.T) {
	const etag = `"deadbeef"`
	cacheFile := filepath.Join(t.TempDir(), "cache", "releases.json")
	var hits, fullBody, notMod int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.Header.Get("If-None-Match") == etag {
			notMod++
			w.WriteHeader(http.StatusNotModified)
			return
		}
		fullBody++
		w.Header().Set("ETag", etag)
		json.NewEncoder(w).Encode(releasesBody("v2.0.0"))
	}))
	defer srv.Close()

	c1 := &Client{APIBaseURL: srv.URL, CacheFile: cacheFile, CacheTTL: time.Hour, ListTimeout: 5 * time.Second}
	if rows, _, err := c1.Releases("o", "r"); err != nil || len(rows) != 1 {
		t.Fatalf("首拉: %v", err)
	}
	if _, err := os.Stat(cacheFile); err != nil {
		t.Fatalf("缓存没落盘: %v", err)
	}

	// "重启"：全新实例，TTL 内 —— 一次都不该打上游。
	c2 := &Client{APIBaseURL: srv.URL, CacheFile: cacheFile, CacheTTL: time.Hour, ListTimeout: 5 * time.Second}
	rows, stale, err := c2.Releases("o", "r")
	if err != nil || stale || len(rows) != 1 || rows[0].TagName != "v2.0.0" {
		t.Fatalf("重启后没接回磁盘缓存: rows=%+v stale=%v err=%v", rows, stale, err)
	}
	if hits != 1 {
		t.Errorf("磁盘缓存没挡住网络: hits=%d", hits)
	}

	// TTL 过期：ETag 也得跨重启生效 —— 走条件请求，不再传全量正文。
	c3 := &Client{APIBaseURL: srv.URL, CacheFile: cacheFile, CacheTTL: time.Nanosecond, ListTimeout: 5 * time.Second}
	if rows, _, err := c3.Releases("o", "r"); err != nil || len(rows) != 1 {
		t.Fatalf("重启后条件刷新: rows=%+v err=%v", rows, err)
	}
	if fullBody != 1 || notMod != 1 {
		t.Errorf("重启后 ETag 失效，又拉了全量: full=%d notMod=%d", fullBody, notMod)
	}

	// 磁盘文件里不许出现 token（密钥红线）。
	c4 := &Client{APIBaseURL: srv.URL, CacheFile: cacheFile, CacheTTL: time.Nanosecond, Token: "s3cret", ListTimeout: 5 * time.Second}
	if _, _, err := c4.RefreshReleases("o", "r"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(cacheFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "s3cret") {
		t.Error("token 被写进了磁盘缓存 —— 密钥红线")
	}
}

// TestRateLimitErrorCarriesRecovery：限流时后端把"多久后恢复"算好，
// 匿名撞墙还要带上 GITHUB_TOKEN 的出路；有 token 时不再劝。
func TestRateLimitErrorCarriesRecovery(t *testing.T) {
	mk := func(token string) error {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(30*time.Minute).Unix(), 10))
			w.WriteHeader(http.StatusForbidden)
		}))
		defer srv.Close()
		_, _, err := (&Client{APIBaseURL: srv.URL, Token: token, ListTimeout: 5 * time.Second}).RefreshReleases("o", "r")
		return err
	}
	anon := mk("")
	if anon == nil || !strings.Contains(anon.Error(), "限流") || !strings.Contains(anon.Error(), "约 30 分钟") {
		t.Fatalf("限流错误没带恢复时间: %v", anon)
	}
	if !strings.Contains(anon.Error(), "GITHUB_TOKEN") {
		t.Errorf("匿名撞限流没提示配 token: %v", anon)
	}
	if authed := mk("ghp_x"); authed == nil || !strings.Contains(authed.Error(), "约 30 分钟") ||
		strings.Contains(authed.Error(), "GITHUB_TOKEN") {
		t.Fatalf("带 token 的限流话术不对: %v", authed)
	}
}
