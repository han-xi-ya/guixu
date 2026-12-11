package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFrpcOfficialFixture(t *testing.T) {
	var archive bytes.Buffer
	z := zip.NewWriter(&archive)
	for _, name := range []string{"frp_1.2.3_windows_amd64/frpc.exe", "frp_1.2.3_windows_amd64/frps.exe", "../escape"} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprint(w, "inert local fixture")
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(archive.Bytes()))
	store := frpcStore{filepath.Join(t.TempDir(), "versions")}
	get := func(_ context.Context, url string) (io.ReadCloser, error) {
		switch url {
		case "https://api.github.com/repos/fatedier/frp/releases/tags/v1.2.3":
			return io.NopCloser(strings.NewReader(fmt.Sprintf(`{"tag_name":"v1.2.3","assets":[{"name":"frp_1.2.3_windows_amd64.zip","digest":"sha256:%s","size":%d}]}`, digest, archive.Len()))), nil
		case "https://github.com/fatedier/frp/releases/download/v1.2.3/frp_1.2.3_windows_amd64.zip":
			return io.NopCloser(bytes.NewReader(archive.Bytes())), nil
		default:
			t.Fatalf("unexpected request: %s", url)
			return nil, nil
		}
	}
	if err := store.install(context.Background(), "../escape", get); err == nil {
		t.Fatal("accepted invalid version")
	}
	if err := store.install(context.Background(), "v1.2.3", get); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(store.root, "v1.2.3"))
	if err != nil || len(entries) != 1 || entries[0].Name() != "frpc.exe" {
		t.Fatal(entries, err)
	}
	digest = strings.Repeat("0", 64)
	other := frpcStore{t.TempDir()}
	if err := other.install(context.Background(), "v1.2.3", get); err == nil {
		t.Fatal("accepted corrupt release")
	}
	if vs, err := other.versions(); err != nil || len(vs) != 0 {
		t.Fatal(vs, err)
	}
}

// In the subprocess the test executable behaves like an offline CLI fixture.
// It does not open sockets or read configuration contents.
func init() {
	if os.Getenv("GUIXU_TEST_FRPC_VERIFY") != "1" {
		return
	}
	if len(os.Args) == 4 && os.Args[1] == "verify" && os.Args[2] == "-c" && os.Args[3] == os.Getenv("GUIXU_TEST_FRPC_PATH") {
		os.Exit(0)
	}
	if len(os.Args) == 3 && os.Args[1] == "-c" && os.Args[2] == os.Getenv("GUIXU_TEST_FRPC_PATH") {
		os.Exit(0)
	}
	fmt.Fprint(os.Stderr, "fixture-sensitive-value")
	os.Exit(1)
}
func TestFrpcConfigOffline(t *testing.T) {
	p := filepath.Join(t.TempDir(), "private config.toml")
	if err := os.WriteFile(p, []byte("# fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := frpcConfig(p); err != nil || got != p {
		t.Fatal(got, err)
	}
	for _, bad := range []string{"relative.toml", `\\server\share\c.toml`, p + ".bad"} {
		if _, err := frpcConfig(bad); err == nil {
			t.Fatal("accepted " + bad)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GUIXU_TEST_FRPC_VERIFY", "1")
	t.Setenv("GUIXU_TEST_FRPC_PATH", p)
	if err := frpcVerify(context.Background(), exe, p); err != nil {
		t.Fatal(err)
	}
	cmd, err := frpcStart(context.Background(), context.Background(), exe, p)
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Wait(); err != nil {
		t.Fatal("offline manual launch failed:", err)
	}
	t.Setenv("GUIXU_TEST_FRPC_PATH", "")
	if err := frpcVerify(context.Background(), exe, p); err == nil || strings.Contains(err.Error(), "fixture-sensitive-value") {
		t.Fatal("verification failure not sanitized")
	}
	if cmd, err := frpcStart(context.Background(), context.Background(), exe, p); cmd != nil || err == nil {
		t.Fatal("launched after validation failure")
	}
}
