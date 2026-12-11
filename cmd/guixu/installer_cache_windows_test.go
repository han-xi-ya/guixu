package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/artifact"
	"guixu/internal/spec"
)

func TestInstallerCacheRestartTamperDelete(t *testing.T) {
	for _, s := range spec.InstalledElectronApps() {
		t.Run(s.ID, func(t *testing.T) {
			const version = "1.2.3"
			root := t.TempDir()
			path, err := installerPackage(root, s, version)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			body := []byte("inert fixture")
			if err = os.WriteFile(path, body, 0600); err != nil {
				t.Fatal(err)
			}
			versions, err := cachedInstallerVersions(root, s)
			if err != nil || len(versions) != 1 || versions[0] != version {
				t.Fatalf("cold list: %v, %v", versions, err)
			}
			releases := []installerRelease{{version: version, digest: fmt.Sprintf("%x", sha256.Sum256(body)), asset: artifact.Asset{Size: int64(len(body))}}}
			ctx := context.Background()
			calls := 0
			launch := func(got string) error {
				calls++
				if got != path {
					t.Fatalf("wrong wizard %q", got)
				}
				if f, e := os.OpenFile(path, os.O_WRONLY, 0); e == nil {
					f.Close()
					t.Fatal("verified bytes not locked at launch")
				}
				return nil
			}
			if err = checkInstaller(ctx, root, s, version, releases, nil); err != nil {
				t.Fatal(err)
			}
			err = checkInstaller(ctx, root, s, version, releases, launch)
			if err != nil || calls != 1 {
				t.Fatalf("explicit launch: %v, calls %d", err, calls)
			}
			before := calls
			body[0] ^= 1
			if err = os.WriteFile(path, body, 0600); err != nil {
				t.Fatal(err)
			}
			if err = checkInstaller(ctx, root, s, version, releases, nil); err == nil {
				t.Fatal("accepted same-size tamper")
			}
			if err = checkInstaller(ctx, root, s, version, releases, launch); err == nil || before != calls {
				t.Fatal("launched tampered bytes")
			}
			extra := filepath.Join(filepath.Dir(path), "unrelated")
			if err = os.WriteFile(extra, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err = deleteInstaller(root, s, version); err == nil {
				t.Fatal("deleted mixed directory")
			}
			if _, err = os.Stat(path); err != nil {
				t.Fatal(err)
			}
			if err = os.Remove(extra); err != nil {
				t.Fatal(err)
			}
			if err = deleteInstaller(root, s, version); err != nil {
				t.Fatal(err)
			}
			versions, err = cachedInstallerVersions(root, s)
			if err != nil || len(versions) != 0 {
				t.Fatalf("cold list after deletion: %v, %v", versions, err)
			}
			if err = checkInstaller(ctx, root, s, version, releases, launch); err == nil || before != calls {
				t.Fatal("launched deleted package")
			}
		})
	}
}
