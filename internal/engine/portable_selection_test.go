package engine

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"guixu/internal/spec"
)

type selectionTransport func(*http.Request) (*http.Response, error)

func (f selectionTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPortableAssetSelectionParity(t *testing.T) {
	for _, kind := range []string{"zip", "bareExe"} {
		t.Run(kind, func(t *testing.T) {
			const anchor = "tool.exe"
			const payload = "local fixture, not executable"
			ext, body := ".exe", []byte(payload)
			if kind == "zip" {
				ext = ".zip"
				body = portableZip(t, map[string]string{anchor: payload})
			}
			s := spec.GitHubPortable{
				ID: "tool", Owner: "sample", Repo: "tool", Exe: anchor,
				AssetKind: kind, AssetPattern: "tool-windows-x64-*" + ext,
			}.Spec()
			const version = "1.2.3"
			good := "tool-windows-x64-" + version + ext
			arm := "tool-windows-arm64-" + version + ext
			for _, tc := range []struct {
				name  string
				names []string
				want  string
			}{
				{"single-match", []string{arm, good}, good},
				{"wrong-architecture", []string{arm}, ""},
				{"ambiguous", []string{good, "tool-windows-x64-debug-" + version + ext}, ""},
			} {
				t.Run(tc.name, func(t *testing.T) {
					rel := fakeRelease{Tag: "v" + version}
					for _, name := range tc.names {
						rel.Assets = append(rel.Assets, fakeAsset{Name: name, Body: body, Digest: digestOf(body)})
					}
					client := newUpstream(t, []fakeRelease{rel})
					var downloads []string
					client.HTTPClient = &http.Client{Transport: selectionTransport(func(r *http.Request) (*http.Response, error) {
						if strings.HasPrefix(r.URL.Path, "/dl/") {
							downloads = append(downloads, strings.TrimPrefix(r.URL.Path, "/dl/"))
						}
						return http.DefaultTransport.RoundTrip(r)
					})}
					h := testHost(t, client)
					list, err := h.ListRemote(s)
					if err != nil || list == nil || list.Err != "" || len(list.Rows) != 1 {
						t.Fatalf("ListRemote: %+v, %v", list, err)
					}
					row := list.Rows[0]
					if row.Version != version || row.Installable() != (tc.want != "") {
						t.Errorf("unexpected release row: %+v", row)
					}
					plan, planErr := h.Plan(s, version)
					if len(downloads) != 0 {
						t.Fatalf("listing or planning fetched %v", downloads)
					}
					result, installErr := h.Install(s, version, false)
					dir := filepath.Join(h.OwnRoot, "versions", s.ID)
					if tc.want == "" {
						if planErr == nil || installErr == nil {
							t.Errorf("rejected release: Plan error %v, Install error %v", planErr, installErr)
						}
						if len(downloads) != 0 {
							t.Errorf("rejected release fetched %v", downloads)
						}
						if _, err := os.Stat(dir); !os.IsNotExist(err) {
							t.Errorf("expected no placement under %s, stat error %v", dir, err)
						}
						return
					}
					if planErr != nil || installErr != nil {
						t.Fatalf("Plan error %v, Install error %v", planErr, installErr)
					}
					if row.Asset != tc.want || plan.Asset != tc.want || result.Asset != tc.want ||
						len(downloads) != 1 || downloads[0] != tc.want {
						t.Errorf("assets: list %q, plan %q, install %q, downloads %v", row.Asset, plan.Asset, result.Asset, downloads)
					}
					got, err := os.ReadFile(filepath.Join(dir, version, anchor))
					if err != nil || string(got) != payload {
						t.Fatalf("installed anchor: %q, %v", got, err)
					}
				})
			}
		})
	}
}
