package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Only enable inside a disposable Windows VM with a trusted WSL2-compatible
// tar rootfs containing sh, chmod and stat. Never accept an existing distro name.
func TestWslRestoreInDisposableVM(t *testing.T) {
	if os.Getenv("GUIXU_DISPOSABLE_WSL_VM") != "yes" {
		t.Skip("requires an explicitly designated disposable VM")
	}
	rootfs, digest := os.Getenv("GUIXU_WSL_ROOTFS_TAR"), os.Getenv("GUIXU_WSL_ROOTFS_SHA256")
	if !filepath.IsAbs(rootfs) || len(digest) != 64 {
		t.Fatal("provide absolute GUIXU_WSL_ROOTFS_TAR and trusted GUIXU_WSL_ROOTFS_SHA256")
	}
	f, err := os.Open(rootfs)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	_, err = io.Copy(hash, f)
	f.Close()
	if err != nil || !strings.EqualFold(fmt.Sprintf("%x", hash.Sum(nil)), digest) {
		t.Fatal("rootfs verification failed", err)
	}
	before, err := lifecycleLocations()
	if err != nil {
		t.Fatal(err)
	}
	if len(before) == 0 {
		t.Fatal("VM needs an existing default distro; refusing to become the default")
	}
	var nonce [12]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	id := "GuixuRestore-" + hex.EncodeToString(nonce[:])
	src, dst := id+"-src", id+"-dst"
	temp, err := os.MkdirTemp("", "guixu-restore-")
	if err != nil {
		t.Fatal(err)
	}
	// Remove files only after a positive readback that neither registration remains.
	t.Cleanup(func() {
		loc, e := lifecycleLocations()
		if e != nil || loc[src] != "" || loc[dst] != "" {
			t.Errorf("retained fixture directory %s: check registrations", temp)
			return
		}
		if e = os.RemoveAll(temp); e != nil {
			t.Error(e)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	verifyBase := func(name, path string) (string, bool) {
		loc, e := lifecycleLocations()
		got := loc[name]
		return got, e == nil && got != "" && strings.EqualFold(filepath.Clean(strings.TrimPrefix(got, `\\?\`)), filepath.Clean(path))
	}
	create := func(name, op, file string) string {
		dir := filepath.Join(temp, name)
		if _, found := before[name]; found {
			t.Fatal("unexpected registration collision")
		}
		t.Cleanup(func() {
			if _, ok := verifyBase(name, dir); !ok {
				return
			}
			clean, stop := context.WithTimeout(context.Background(), time.Minute)
			defer stop()
			if _, e := lifecycleRun(clean, "wsl.exe", "--unregister", name); e != nil {
				t.Error(e)
			}
		})
		p := instancePlan{op: op, newName: name, dir: dir, file: file}
		if _, e := p.execute(ctx); e != nil {
			t.Fatal(e)
		}
		base, ok := verifyBase(name, dir)
		if !ok {
			t.Fatal("unexpected registered location", name)
		}
		return base
	}
	run := func(args ...string) string {
		v, e := lifecycleRun(ctx, "wsl.exe", args...)
		if e != nil {
			t.Fatal(e)
		}
		return strings.TrimSpace(v)
	}
	base := create(src, "导入 tar", rootfs)
	marker := hex.EncodeToString(nonce[:])
	run("--distribution", src, "--user", "root", "--exec", "/bin/sh", "-ec", `umask 077; printf '%s' "$1" > /guixu-restore-proof; chmod 640 /guixu-restore-proof`, "sh", marker)
	run("--terminate", src)
	archive := filepath.Join(temp, "backup.tar.gz")
	if _, e := (instancePlan{op: "导出 tar.gz", name: src, base: base, file: archive}).execute(ctx); e != nil {
		t.Fatal(e)
	}
	create(dst, "导入 tar.gz", archive)
	if got := run("--distribution", dst, "--user", "root", "--exec", "/bin/sh", "-ec", `cat /guixu-restore-proof; printf ':'; stat -c %a /guixu-restore-proof`); got != marker+":640" {
		t.Fatalf("restored content or permissions differ: %q", got)
	}
}
