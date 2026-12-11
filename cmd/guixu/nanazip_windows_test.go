package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNanaStableAssets(t *testing.T) {
	digest := "sha256:" + strings.Repeat("1", 64)
	entry := func(tag, name, sum string, pre, draft bool) string {
		return fmt.Sprintf(`{"tag_name":%q,"prerelease":%t,"draft":%t,"assets":[{"name":%q,"size":3,"digest":%q}]}`, tag, pre, draft, name, sum)
	}
	list, err := nanaParse([]byte("[" + strings.Join([]string{
		entry("7.0.9.0", "NanaZip_7.0.9.0.msixbundle", digest, false, false),
		entry("7.0.10.0", "NanaZip_7.0.10.0.msixbundle", digest, false, false),
		entry("7.0.11.0", "NanaZipPreview_7.0.11.0.msixbundle", digest, false, false),
		entry("7.0.12.0", "NanaZip_7.0.12.0.msixbundle", "", false, false),
		entry("7.0.13.0", "NanaZip_7.0.13.0.msixbundle", digest, true, false),
		entry("7.0.14.0", "NanaZip_7.0.14.0.msixbundle", digest, false, true),
	}, ",") + "]"))
	if err != nil || len(list) != 2 || list[0].version != "7.0.10.0" || list[1].version != "7.0.9.0" {
		t.Fatalf("list=%v err=%v", list, err)
	}
}

func TestNanaVerifyDownload(t *testing.T) {
	r := nanaRelease{size: 3, digest: "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"}
	for _, s := range []string{"abc", "ab", "abcd", "acb"} {
		err := r.copyVerified(io.Discard, strings.NewReader(s))
		if (err == nil) != (s == "abc") {
			t.Errorf("%q: %v", s, err)
		}
	}
}

func TestNanaConfirmationAndReadback(t *testing.T) {
	p := windowsPackage{family: "stable"}
	order, _ := nanaVersion("1.0.0.0")
	for _, target := range []nanaRelease{{}, {version: "1.0.0.0", order: order}} {
		if _, err := nanaDeploy(context.Background(), p, "2.0.0.0", target, false); err == nil || !strings.Contains(err.Error(), "确认") {
			t.Fatalf("unconfirmed: %v", err)
		}
	}
	for _, tc := range []struct {
		family, got, want string
		ok                bool
	}{
		{"stable", "1.0.0.0", "2.0.0.0", false}, {"preview", "2.0.0.0", "2.0.0.0", false},
		{"stable", "2.0.0.0", "", false}, {"", "", "", true}, {"stable", "2.0.0.0", "2.0.0.0", true},
	} {
		_, err := nanaVerifyResult(p, packageSnapshot{Family: tc.family, Version: tc.got}, tc.want)
		if (err == nil) != tc.ok {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}

func TestNanaCacheLifecycle(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LocalAppData", root)
	r := nanaRelease{version: "1.0.0.0", size: 3, digest: "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"}
	path, err := nanaCachePath(r)
	if err != nil || !strings.EqualFold(filepath.Dir(path), filepath.Join(root, "guixu", "nanazip")) {
		t.Fatalf("unexpected fixture path %q: %v", path, err)
	}
	if err := nanaStore(context.Background(), path, r, strings.NewReader("abc"), nil); err != nil {
		t.Fatal(err)
	}
	if err := nanaStore(context.Background(), path, r, strings.NewReader("bad"), nil); err == nil {
		t.Fatal("published corrupt replacement")
	}
	ctx := context.Background()
	if _, err := nanaCacheAction(ctx, r, "复核缓存"); err != nil {
		t.Fatalf("valid cache not preserved: %v", err)
	}
	if err := os.WriteFile(path, []byte("acb"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := nanaCacheAction(ctx, r, "复核缓存"); err == nil {
		t.Fatal("trusted modified cache")
	}
	if _, err := nanaCacheAction(ctx, r, "删除缓存"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("cache not removed: %v", err)
	}
}
