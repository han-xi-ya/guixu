package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"guixu/internal/artifact"
	"guixu/internal/spec"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallerDownloadCache(t *testing.T) {
	body := []byte("not executable")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body) }))
	defer srv.Close()
	for _, s := range spec.InstalledElectronApps() {
		t.Run(s.ID, func(t *testing.T) {
			tag, name := "desktop-v1.2.3", "Douzy-Setup-1.2.3.exe"
			if s.ID == "recordly" {
				tag, name = "v1.2.3-beta.1", "Recordly-windows-x64.exe"
			}
			a := artifact.Asset{Name: name, Size: int64(len(body)), URL: srv.URL, Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(body))}
			rows := installerCandidates(s, []artifact.Release{{TagName: tag, Draft: true, Assets: []artifact.Asset{a}}, {TagName: "other", Assets: []artifact.Asset{a}}, {TagName: tag, Assets: []artifact.Asset{a, a}}, {TagName: tag, Assets: []artifact.Asset{a}, Prerelease: s.ID == "recordly"}})
			if len(rows) != 1 || rows[0].pre != (s.ID == "recordly") {
				t.Fatalf("candidates %+v", rows)
			}
			client := &artifact.Client{Mirrors: []string{""}}
			root := t.TempDir()
			dir, err := saveInstaller(context.Background(), client, root, s.ID, rows[0], nil)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || string(data) != string(body) {
				t.Fatal("wrong saved content", err)
			}
			if _, err = saveInstaller(context.Background(), client, root, s.ID, rows[0], nil); err == nil {
				t.Fatal("overwrote existing cache")
			}
			rows[0].digest = fmt.Sprintf("%x", sha256.Sum256(nil))
			other := t.TempDir()
			if _, err = saveInstaller(context.Background(), client, other, s.ID, rows[0], nil); err == nil {
				t.Fatal("accepted bad hash")
			}
			if _, err = os.Stat(filepath.Join(other, "cache", "installers", s.ID, rows[0].version)); !os.IsNotExist(err) {
				t.Fatal("published unverified package", err)
			}
		})
	}
}
