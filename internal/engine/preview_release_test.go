package engine

import (
	"guixu/internal/artifact"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMirrorPreviewCannotAuthorizeInstall(t *testing.T) {
	official := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "down", 503) }))
	defer official.Close()
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"tag_name":"v1.2.3","assets":[{"name":"airsnip-1.2.3-win-x64.zip","browser_download_url":"https://example.invalid/a","digest":"sha256:` + strings.Repeat("a", 64) + `"}]}]`))
	}))
	defer mirror.Close()
	h := testHost(t, &artifact.Client{APIBaseURL: official.URL, PreviewBases: []string{mirror.URL}})
	s := airsnipSpec(t)
	list, err := h.ListRemote(s)
	if err != nil || list.Err != "" || len(list.Rows) != 1 || list.Rows[0].Version != "1.2.3" || list.Rows[0].Installable() || list.Rows[0].DigestHex != "" {
		t.Fatalf("preview: %+v, %v", list, err)
	}
	if _, err := h.Plan(s, "1.2.3"); err == nil {
		t.Fatal("mirror authorized install")
	}
}
