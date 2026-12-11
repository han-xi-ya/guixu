package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type wslTransport func(*http.Request) (*http.Response, error)

func (f wslTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWslSaveMSI(t *testing.T) {
	const payload = "test MSI bytes"
	const tag = "2.6.3"
	const name = "wsl.2.6.3.0.x64.msi"
	a := wslMSI{Name: name, Size: int64(len(payload)), Digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(payload))), URL: wslReleaseSite + "/download/" + tag + "/" + name}
	for _, mode := range []string{"success", "corrupt", "truncated", "cancel", "existing", "foreign", "traversal", "no-digest"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			asset, body := a, payload
			path := filepath.Join(dir, name)
			switch mode {
			case "corrupt":
				body = strings.ToUpper(body)
			case "truncated":
				body = body[:2]
			case "existing":
				if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			case "foreign":
				asset.URL = "https://example.com/" + name
			case "traversal":
				asset.Name = "../" + name
			case "no-digest":
				asset.Digest = ""
			}
			client := &http.Client{Transport: wslTransport(func(r *http.Request) (*http.Response, error) {
				if mode == "foreign" || mode == "traversal" || mode == "no-digest" {
					t.Fatal("invalid asset fetched")
				}
				return &http.Response{StatusCode: 200, ContentLength: -1, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			var got int64
			err := wslSaveMSI(ctx, client, tag, asset, dir, func(n int64) {
				got = n
				if mode == "cancel" {
					stop()
				}
			})
			if (mode == "success") != (err == nil) {
				t.Fatalf("err = %v", err)
			}
			if mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatalf("cancel: %v", err)
			}
			files, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "existing" || mode == "success" {
				b, e := os.ReadFile(path)
				want := payload
				if mode == "existing" {
					want = "keep"
				} else if got != a.Size {
					t.Fatalf("progress = %d", got)
				}
				if e != nil || string(b) != want || len(files) != 1 {
					t.Fatalf("published %q, %v; files %v", b, e, files)
				}
			} else if len(files) != 0 {
				t.Fatalf("partial files: %v", files)
			}
		})
	}
}

func TestWslReleaseArchitecture(t *testing.T) {
	for _, arch := range []string{"arm64", "x64", "x86"} {
		name := "wsl.2.6.3.0." + arch + ".msi"
		a := wslMSI{Name: name, URL: wslReleaseSite + "/download/2.6.3/" + name, Size: 100}
		want := arch
		if arch == "x86" {
			want = ""
		}
		if got := a.architecture("2.6.3"); got != want {
			t.Fatalf("%s: %q", arch, got)
		}
	}
}
