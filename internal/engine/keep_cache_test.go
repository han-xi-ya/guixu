package engine

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/ledger"
)

func TestKeepCachePreservesExistingAndRejectsInvalidLayout(t *testing.T) {
	s := airsnipSpec(t)
	const name = "airsnip-v1.4.0-win-x64.zip"
	for _, mode := range []string{"same", "conflict", "missing-anchor"} {
		t.Run(mode, func(t *testing.T) {
			member := s.Layout.Anchor
			if mode == "missing-anchor" {
				member = "readme.txt"
			}
			body := portableZip(t, map[string]string{member: "fixture"})
			h := testHost(t, newUpstream(t, oneRelease("v1.4.0", name, body)))
			h.KeepZip = true
			target := filepath.Join(h.cacheDir(), name)
			old := body
			if mode == "conflict" {
				old = []byte("another release")
			}
			if mode != "missing-anchor" {
				if err := os.MkdirAll(h.cacheDir(), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target, old, 0600); err != nil {
					t.Fatal(err)
				}
			}
			_, err := h.Install(s, "1.4.0", false)
			if (err == nil) != (mode == "same") {
				t.Fatalf("install: %v", err)
			}
			if got := ledger.InstalledHere(h.OwnRoot, s.ID, "1.4.0"); got != (mode == "same") {
				t.Fatalf("installed=%t", got)
			}
			book, err := ledger.ReadOwnLedger(h.OwnRoot)
			if err != nil {
				t.Fatal(err)
			}
			if (book.Entries[s.ID] != nil) != (mode == "same") {
				t.Fatalf("unexpected ledger: %+v", book)
			}
			got, err := os.ReadFile(target)
			if mode == "missing-anchor" {
				if !os.IsNotExist(err) {
					t.Fatalf("invalid package was published: %v", err)
				}
			} else if err != nil || !bytes.Equal(got, old) {
				t.Fatalf("cache changed: %v", err)
			}
		})
	}
}
