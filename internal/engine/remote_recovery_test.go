package engine

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"guixu/internal/artifact"
	"guixu/internal/spec"
)

func TestRemoteOfficialRecoveryRestoresInstallability(t *testing.T) {
	const tag = "v1.1.2"
	payload := `[{"tag_name":"v1.1.2","assets":[{"name":"airsnip-v1.1.2-win-x64.zip","size":2,"browser_download_url":"https://example.invalid/file","digest":"sha256:` + strings.Repeat("a", 64) + `"}]}]`
	var status atomic.Int32
	official := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		switch code := int(status.Load()); code {
		case 0:
			io.WriteString(w, "[]")
		case http.StatusOK:
			io.WriteString(w, payload)
		default:
			w.WriteHeader(code)
		}
	}))
	defer official.Close()
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, payload)
	}))
	defer mirror.Close()
	s, _ := spec.Get("airsnip")
	client := &artifact.Client{APIBaseURL: official.URL, CacheTTL: time.Hour}
	h := &Host{OwnRoot: t.TempDir(), Art: client}
	load := func(code int) *RemoteList {
		t.Helper()
		status.Store(int32(code))
		list, err := h.ListRemote(s)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	for _, tc := range []struct {
		status int
		action string
	}{
		{407, "检查代理设置"}, {429, "等待限流解除"},
	} {
		list := load(tc.status)
		if !strings.Contains(list.Err, tc.action) || len(list.Rows) != 0 {
			t.Fatalf("HTTP %d: %+v", tc.status, list)
		}
	}
	client.PreviewBases = []string{mirror.URL}
	preview := load(429)
	if preview.Err != "" || !strings.Contains(preview.Notice, "只读镜像") || len(preview.Rows) != 1 ||
		preview.Rows[0].Installable() || preview.Rows[0].DigestHex != "" {
		t.Fatalf("mirror was trusted or not identified: %+v", preview)
	}
	assertRecovered := func() *RemoteList {
		t.Helper()
		list := load(http.StatusOK)
		if list.Err != "" || list.Notice != "" || list.FromCache || len(list.Rows) != 1 ||
			list.Rows[0].Tag != tag || !list.Rows[0].Installable() || list.Rows[0].DigestHex == "" {
			t.Fatalf("official release did not regain installability: %+v", list)
		}
		return list
	}
	live := assertRecovered()
	stale := load(429)
	if !stale.FromCache || stale.FetchedAt != live.FetchedAt || len(stale.Rows) != 1 ||
		stale.Rows[0].Installable() || !strings.Contains(stale.Notice, "旧缓存") || !strings.Contains(stale.Notice, "限流") {
		t.Fatalf("expired official list lost its provenance: %+v", stale)
	}
	assertRecovered()
	empty := load(0)
	if empty.Err != "" || len(empty.Rows) != 0 || !strings.Contains(empty.Notice, "待发布后刷新") {
		t.Fatalf("empty official list not distinguished from failure: %+v", empty)
	}
}
