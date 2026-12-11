package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"guixu/internal/artifact"
)

func hexSum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func testPlan(content []byte) Plan {
	name := "guixu-v9.9.9-windows-x64.exe"
	return Plan{
		Version:   "v9.9.9",
		AssetName: name,
		Size:      int64(len(content)),
		Digest:    hexSum(content),
		Asset: artifact.Asset{
			Name:   name,
			Size:   int64(len(content)),
			Digest: "sha256:" + hexSum(content),
		},
	}
}

// fakeClient 是只走本地假服务器的取数客户端（不触网）。
func fakeClient() *artifact.Client {
	return &artifact.Client{
		Mirrors:      []string{""},
		HTTPClient:   http.DefaultClient,
		FetchTimeout: 10 * time.Second,
	}
}

func TestDownloadHappyPath(t *testing.T) {
	good := []byte("新版归墟的字节")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(good)
	}))
	defer srv.Close()
	p := testPlan(good)
	p.Asset.URL = srv.URL + "/guixu.exe"
	dir := t.TempDir()
	path, size, err := Download(context.Background(), fakeClient(), p, dir)
	if err != nil {
		t.Fatal(err)
	}
	if size != int64(len(good)) {
		t.Errorf("回报大小 %d ≠ 声明 %d", size, len(good))
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(good) {
		t.Errorf("落盘内容不对：%q（err=%v）", got, err)
	}
	if filepath.Base(path) != p.AssetName {
		t.Errorf("明文路径不以资产名收尾：%s", path)
	}
}

// 摘要不符 = 就地删除，返回错误时盘上**保证没有**那个文件。
// （坏内容与好内容等长，才测得到摘要闸本身而不是尺寸闸。）
func TestDownloadDigestMismatchDeletes(t *testing.T) {
	good := []byte("真新版字节数")
	bad := append([]byte(nil), good...)
	bad[0] ^= 0xff
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bad)
	}))
	defer srv.Close()
	p := testPlan(good)
	p.Asset.URL = srv.URL + "/guixu.exe"
	dir := t.TempDir()
	_, _, err := Download(context.Background(), fakeClient(), p, dir)
	if !errors.Is(err, artifact.ErrDigestMismatch) {
		t.Fatalf("没报摘要不符：%v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("摘要不符还留了半成品：%v", entries)
	}
}

// 实收超出上游声明 = 断流不装，同样不许留件。
func TestDownloadOverLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("远超声明的字节流远超声明的字节流"))
	}))
	defer srv.Close()
	good := []byte("小包")
	p := testPlan(good)
	p.Asset.URL = srv.URL + "/guixu.exe" // Size 仍按声明的 6 字节
	dir := t.TempDir()
	if _, _, err := Download(context.Background(), fakeClient(), p, dir); err == nil {
		t.Fatal("超限还报成功")
	} else if !strings.Contains(err.Error(), "超过") {
		t.Errorf("错误没说卡在尺寸闸：%v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("超限留下了半成品：%v", entries)
	}
}

// 镜像兜底：第一条镜像吐坏包，摘要闸拦下后回落直连，成功且落盘是真字节。
func TestDownloadMirrorFallback(t *testing.T) {
	good := []byte("好包内容")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "corrupt") {
			_, _ = w.Write([]byte("镜像被换过的内容"))
			return
		}
		_, _ = w.Write(good)
	}))
	defer srv.Close()
	p := testPlan(good)
	p.Asset.URL = srv.URL + "/guixu.exe"
	client := &artifact.Client{
		Mirrors:      []string{srv.URL + "/corrupt/?m=", ""},
		HTTPClient:   srv.Client(),
		FetchTimeout: 10_000_000_000,
	}
	dir := t.TempDir()
	path, _, err := Download(context.Background(), client, p, dir)
	if err != nil {
		t.Fatalf("镜像坏了该回落直连：%v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(good) {
		t.Errorf("兜底后落盘的不是真字节：%q", got)
	}
}

// 无摘要的计划根本出不了门（连请求都不该发；假 Fetcher 一次都不许被叫）。
func TestDownloadRefusesEmptyDigest(t *testing.T) {
	counting := &countFetcher{}
	p := Plan{AssetName: "guixu-v9.9.9-windows-x64.exe"}
	if _, _, err := Download(context.Background(), counting, p, t.TempDir()); !errors.Is(err, artifact.ErrNoDigest) {
		t.Fatalf("没按无摘要拒下载：%v", err)
	}
	if counting.calls != 0 {
		t.Error("摘要都没验就把请求递给了取数层")
	}
}

type countFetcher struct{ calls int }

func (f *countFetcher) FetchContext(context.Context, artifact.Asset, string, string, func(done, total int64)) (*artifact.Fetched, error) {
	f.calls++
	return nil, errors.New("不该被调用")
}

// Fetcher 报错误留了半成品时，Download 兜底删干净（对外口径：出错 ⇒ 盘上没件）。
func TestDownloadRemovesLeftoverOnFetchError(t *testing.T) {
	leftover := &sloppyFetcher{content: []byte("半截文件")}
	p := Plan{AssetName: "guixu-v9.9.9-windows-x64.exe", Digest: strings.Repeat("b", 64)}
	dir := t.TempDir()
	if _, _, err := Download(context.Background(), leftover, p, dir); err == nil {
		t.Fatal("假 Fetcher 报了错，Download 却装成功")
	}
	if _, err := os.Stat(filepath.Join(dir, p.AssetName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Download 没兜住半截文件：%v", err)
	}
}

type sloppyFetcher struct{ content []byte }

func (f *sloppyFetcher) FetchContext(_ context.Context, _ artifact.Asset, _, dst string, _ func(done, total int64)) (*artifact.Fetched, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(dst, f.content, 0o644); err != nil {
		return nil, err
	}
	return nil, errors.New("模拟：写了一半才断，没清盘")
}
