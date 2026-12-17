package standalone

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"guixu/internal/artifact"
)

type releaseTestTransport func(*http.Request) (*http.Response, error)

func (f releaseTestTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func releaseTestClient(t *testing.T, fixtures map[string]string) *http.Client {
	t.Helper()
	return &http.Client{Transport: releaseTestTransport(func(req *http.Request) (*http.Response, error) {
		body, ok := fixtures[req.URL.String()]
		if !ok {
			t.Fatalf("unexpected metadata request %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1}, nil
	})}
}

const sourceTestDigest = "1884bd6f1669c573bb158d6ccb9561fbd0f041f24eb67fa0897cca8c02c8c3fa"

func TestResolveClaudeRelease(t *testing.T) {
	const version = "2.1.348"
	base := claudeReleaseBase + "/" + version + "/"
	for _, tc := range []struct {
		arch, platform string
		size           int64
	}{
		{"amd64", "win32-x64", 316988064},
		{"arm64", "win32-arm64", 335648928},
	} {
		t.Run(tc.arch, func(t *testing.T) {
			client := releaseTestClient(t, map[string]string{
				claudeReleaseBase + "/latest": version + "\n",
				base + "manifest.json": fmt.Sprintf(`{"version":%q,"platforms":{%q:{"binary":"claude.exe","checksum":%q,"size":%d}}}`,
					version, tc.platform, sourceTestDigest, tc.size),
			})
			want := Release{Version: version, Asset: artifact.Asset{Name: "claude.exe", Size: tc.size, Digest: "sha256:" + sourceTestDigest, URL: base + tc.platform + "/claude.exe"}}
			got, err := resolveRelease(context.Background(), client, Tool{ID: "claude"}, tc.arch)
			if err != nil || got != want {
				t.Fatalf("release = %+v, %v; want %+v", got, err, want)
			}
		})
	}
}

func TestResolveClaudeRejectsInvalidMetadata(t *testing.T) {
	manifest := fmt.Sprintf(`{"version":"2.1.348","platforms":{"win32-x64":{"binary":"claude.exe","checksum":%q,"size":316988064}}}`, sourceTestDigest)
	for _, tc := range []struct{ name, latest, manifest string }{
		{"unsafe version", "../../2.1.348", manifest},
		{"prerelease version", "2.1.348-rc.1", manifest},
		{"oversized streaming pointer", "2.1.348" + strings.Repeat(" ", 64), manifest},
		{"mismatched release", "2.1.348", strings.Replace(manifest, "2.1.348", "2.1.349", 1)},
		{"wrong executable name", "2.1.348", strings.Replace(manifest, "claude.exe", "claude.zip", 1)},
		{"missing digest", "2.1.348", strings.Replace(manifest, sourceTestDigest, "", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := releaseTestClient(t, map[string]string{
				claudeReleaseBase + "/latest":                tc.latest,
				claudeReleaseBase + "/2.1.348/manifest.json": tc.manifest,
			})
			if got, err := resolveRelease(context.Background(), client, Tool{ID: "claude"}, "amd64"); err == nil {
				t.Fatalf("resolved invalid Claude release: %+v", got)
			}
		})
	}
}

func TestResolveReleaseDoesNotFollowMetadataRedirects(t *testing.T) {
	client := &http.Client{Transport: releaseTestTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != claudeReleaseBase+"/latest" {
			t.Fatalf("followed untrusted metadata redirect: %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {"https://example.test/latest"}}, Body: http.NoBody}, nil
	})}
	if got, err := resolveRelease(context.Background(), client, Tool{ID: "claude"}, "amd64"); err == nil {
		t.Fatalf("resolved redirected release: %+v", got)
	}
}

func TestResolveCodexRelease(t *testing.T) {
	const tag = "rust-v0.178.0"
	base := codexDownloadBase + tag + "/"
	const name = "codex-package-x86_64-pc-windows-msvc.tar.gz"
	const arm = "codex-package-aarch64-pc-windows-msvc.tar.gz"
	digest := "sha256:" + sourceTestDigest
	amdAsset := fmt.Sprintf(`{"name":%q,"size":205782781,"digest":%q,"browser_download_url":%q}`, name, digest, base+name)
	armAsset := fmt.Sprintf(`{"name":%q,"size":189978824,"digest":%q,"browser_download_url":%q}`, arm, digest, base+arm)
	body := fmt.Sprintf(`{"tag_name":%q,"draft":false,"prerelease":false,"assets":[%s,%s]}`, tag, amdAsset, armAsset)
	for _, tc := range []struct {
		name, arch, body string
		want             artifact.Asset
	}{
		{"amd64", "amd64", body, artifact.Asset{Name: name, URL: base + name, Digest: digest, Size: 205782781}},
		{"arm64", "arm64", body, artifact.Asset{Name: arm, URL: base + arm, Digest: digest, Size: 189978824}},
		{"pre-release", "amd64", strings.Replace(body, `"prerelease":false`, `"prerelease":true`, 1), artifact.Asset{}},
		{"draft", "amd64", strings.Replace(body, `"draft":false`, `"draft":true`, 1), artifact.Asset{}},
		{"wrong tag", "amd64", strings.Replace(body, tag, "v0.178.0", 1), artifact.Asset{}},
		{"wrong download origin", "amd64", strings.Replace(body, "github.com", "github.com.example.test", 1), artifact.Asset{}},
		{"wrong download tag", "amd64", strings.Replace(body, base+name, codexDownloadBase+"rust-v0.177.0/"+name, 1), artifact.Asset{}},
		{"duplicate asset", "amd64", strings.Replace(body, armAsset, amdAsset, 1), artifact.Asset{}},
		{"wrong hash algorithm", "amd64", strings.Replace(body, "sha256:", "sha512:", 1), artifact.Asset{}},
		{"oversized asset", "amd64", strings.Replace(body, "205782781", "1073741825", 1), artifact.Asset{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := releaseTestClient(t, map[string]string{codexLatestURL: tc.body})
			got, err := resolveRelease(context.Background(), client, Tool{ID: "codex"}, tc.arch)
			if tc.want.Name == "" {
				if err == nil {
					t.Fatalf("resolved invalid Codex release: %+v", got)
				}
				return
			}
			if want := (Release{Version: "0.178.0", Asset: tc.want}); err != nil || got != want {
				t.Fatalf("release = %+v, %v; want %+v", got, err, want)
			}
		})
	}
}

// Real signed fixture from the Stencil 19.7.0 release. Exact bytes matter,
// including the final LF; these tests do not contact the network.
const signedOmpFixture = `product omp
version 19.7.0
channel stable
source can1357/oh-my-pi@3f8bb10314a384db288cd724e52bcb93b590217c
file f392147ef836de1982375d83b3449bf394fcadef0f5b849c008e660e17aea6ab 305104176 macos-arm64 omp-darwin-arm64
file 991ef3092f50100ccf9d70f42f01a52cd5f5b6f33e0cb5caf0b3a5451dabbe2a 318535328 macos-x86_64 omp-darwin-x64
file 00f305e4c1f233ff96893ed0c2483a00caa2b73277da087e3d6284c4c9372435 325962744 linux-arm64 omp-linux-arm64
file 09b4c28d5bee778c28bcb792b8c856e5c14a7b3859a93d46aad9ac834589c9e8 318184664 linux-musl-arm64 omp-linux-musl-arm64
file 47f89ecee66a2a460242fa09735f023ff118c8a627f3b6b3141e49605bdb159a 322500120 linux-musl-x86_64 omp-linux-musl-x64
file 105989583211dddb13a9c56c0e671f380e33f15ab7f7e4a04250e7eaa441a216 328870064 linux-x86_64 omp-linux-x64
file a19785e80c0b8e1a8aadae70c5ee5ded3cc245ee21d5efe0a55a08fdc3a287ac 316039424 windows-arm64 omp-windows-arm64.exe
file 43ab1df0c9280f422036f88ac43d76f5c7e6117727ecc543a2d26c5496907e61 333872896 windows-x86_64 omp-windows-x64.exe
file 43c68eefe79d99e952bf9d37d2043c847db225bb85dce94bc1dccb6ac1326cb5 836131 web-wasm32 export-viewer-43c68eefe79d99e952bf9d37d2043c847db225bb85dce94bc1dccb6ac1326cb5.js
`

const ompFixtureSignature = "PU73oUJO/J2jwpYxmjn/AMUXI31o47Ery60nRP63++CceC6qNP0lisOTGLNywQgzbhXjywnLEyC2q3tNJIognz7GFnhuzu9R0O8NXinAuzU8SQQYf0fO4o8eyYYqaVCtnjFhc9OCKAwsoEbDOQyCqkazBQDItkhGuCYI9VOHohvTZdXlY3uv6r8Nams9SxxT/G8NrWof1VziHX/1EOXFFa4L28+5LRRHvaJZjx1oI99f+xeqXRi3eKW36rP1nfyrYVjViY6JhYMauUCwQp+DhNuHEJ1hWBFySBaMmtEHAHsIqZf7MXu6aXlPBeItQxIY0/3GaSRUvSFSlz6D4A4Pd7EDzS1hCxrX5tMzjsyczVMQNzFk4WX+Lz0K4UHiQqTEdqFVYBFX63s0YkDfBwIW3zCMn2upmfdurAQTDiPp5EAoSxW5UnVF02yiceGUxyQvUEMjipXFzyZnru+CD9j3uNnl9bftonFUQIYDwMYsQXQdQ1J29uewirarLLur57DT"

func TestResolveOmpSignedRelease(t *testing.T) {
	const id = "20261215-203217-3f8bb10"
	signature, err := base64.StdEncoding.DecodeString(ompFixtureSignature)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		label, arch, target, name, version, manifest, downloadOverride string
		size                                                           int64
		digest                                                         string
	}{
		{"amd64", "amd64", "x86_64", "omp-windows-x64.exe", "19.7.0", signedOmpFixture, "", 333872896, "43ab1df0c9280f422036f88ac43d76f5c7e6117727ecc543a2d26c5496907e61"},
		{"arm64", "arm64", "arm64", "omp-windows-arm64.exe", "19.7.0", signedOmpFixture, "", 316039424, "a19785e80c0b8e1a8aadae70c5ee5ded3cc245ee21d5efe0a55a08fdc3a287ac"},
		{"tampered size", "amd64", "x86_64", "omp-windows-x64.exe", "19.7.0", strings.Replace(signedOmpFixture, "333872896", "333872897", 1), "", 0, ""},
		{"valid signature on another version", "amd64", "x86_64", "omp-windows-x64.exe", "19.7.1", signedOmpFixture, "", 0, ""},
		{"rollback below floor", "amd64", "x86_64", "omp-windows-x64.exe", "19.6.0", "", "", 0, ""},
		{"off-origin download", "amd64", "x86_64", "omp-windows-x64.exe", "19.7.0", "", "https://dl.stencil.so.example.test/builds/omp/" + id + "/omp-windows-x64.exe", 0, ""},
	} {
		t.Run(tc.label, func(t *testing.T) {
			url := ompDownloadBase + id + "/" + tc.name
			if tc.downloadOverride != "" {
				url = tc.downloadOverride
			}
			latest := ompBuildBase + "/api/products/omp/latest/windows-" + tc.target + "?channel=stable"
			manifest := ompBuildBase + "/web/omp/" + tc.version + "/omp-build-manifest.txt"
			// Signed size and digest take precedence over the unsigned file metadata.
			fixtures := map[string]string{latest: fmt.Sprintf(`{"build":{"product":"omp","channel":"stable","id":%q,"version":%q},"file":{"name":%q,"platform":"windows","arch":%q,"size":1,"sha256":"not-the-official-digest"},"download":%q}`, id, tc.version, tc.name, tc.target, url)}
			if tc.manifest != "" {
				fixtures[manifest], fixtures[manifest+".sig"] = tc.manifest, string(signature)
			}
			got, err := resolveRelease(context.Background(), releaseTestClient(t, fixtures), Tool{ID: "omp"}, tc.arch)
			if tc.size == 0 {
				if err == nil {
					t.Fatalf("resolved invalid Oh My Pi release: %+v", got)
				}
				return
			}
			want := Release{Version: tc.version, Asset: artifact.Asset{Name: tc.name, Size: tc.size, Digest: "sha256:" + tc.digest, URL: url}}
			if err != nil || got != want {
				t.Fatalf("release = %+v, %v; want %+v", got, err, want)
			}
		})
	}
}
