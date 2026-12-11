package engine

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"guixu/internal/artifact"
	"guixu/internal/spec"
)

func TestSitePortableReleaseDigest(t *testing.T) {
	for _, tc := range []struct {
		name   string
		sha256 string
		allow  bool
	}{
		{"MD5 only", "", false},
		{"MD5 mislabeled SHA256", strings.Repeat("a", 32), false},
		{"official SHA256", strings.Repeat("b", 64), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const zipName = "GuoheView_v3.5.0.132-便携版.zip"
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/release" {
					http.NotFound(w, r)
					return
				}
				files := []map[string]any{}
				for _, name := range []string{"GuoheView_v3.5.0.132-安装包.exe", zipName} {
					files = append(files, map[string]any{"name": name, "url": "https://" + r.Host + "/download", "size": 300, "md5": strings.Repeat("a", 32), "sha256": tc.sha256})
				}
				json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
					"channel": "stable", "version": "3.5.0", "version_code": 132, "files": files,
				}})
			}))
			defer server.Close()
			s, ok := spec.Get("guoheview")
			if !ok {
				t.Fatal("missing spec")
			}
			s.Source.FeedURL = server.URL + "/release"
			h := &Host{OwnRoot: t.TempDir(), Art: &artifact.Client{HTTPClient: server.Client()}}
			list, err := h.ListRemote(s)
			if err != nil || list.Err != "" || len(list.Rows) != 1 {
				t.Fatalf("remote: %+v, %v", list, err)
			}
			row := list.Rows[0]
			if row.Version != "3.5.0.132" || row.Asset != zipName || row.Installable() != tc.allow {
				t.Fatalf("wrong portable release: %+v", row)
			}
			plan, err := h.Plan(s, row.Version)
			if tc.allow {
				if err != nil || plan.SHA256 != tc.sha256 {
					t.Fatalf("official digest: %+v, %v", plan, err)
				}
			} else if err == nil || row.DigestHex != "" {
				t.Fatalf("accepted weak checksum: %+v", row)
			}
		})
	}
}
