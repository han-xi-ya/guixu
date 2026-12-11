package migrate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

func TestFailedMigrationCleansOnlyItsPlacement(t *testing.T) {
	for _, existing := range []string{"absent", "empty", "other-version", "empty-destination"} {
		t.Run(existing, func(t *testing.T) {
			a := newAdopter(t)
			src := t.TempDir()
			files, size := mkTree(t, src, "main.exe", nil)
			dest := dataroot.VersionDirIn(a.OwnRoot, "demo", "2")
			parent := filepath.Dir(dest)
			switch existing {
			case "empty":
				if err := os.MkdirAll(parent, 0o755); err != nil {
					t.Fatal(err)
				}
			case "other-version":
				mkTree(t, filepath.Join(parent, "1"), "main.exe", nil)
			case "empty-destination":
				if err := os.MkdirAll(dest, 0o755); err != nil {
					t.Fatal(err)
				}
			}

			// Simulate a source that changed between planning and copying.
			plan := &Plan{ID: "demo", Version: "2", From: src, To: dest, Anchor: "main.exe", Files: files, Bytes: size + 1}
			s := spec.Spec{ID: plan.ID, Layout: spec.Layout{Anchor: plan.Anchor}}
			if err := a.place(s, plan, &ledger.OwnLedger{}); err == nil || !strings.Contains(err.Error(), "复核不一致") {
				t.Fatalf("unexpected migration result: %v", err)
			}
			entries, err := os.ReadDir(parent)
			if existing == "absent" {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("first attempt left software directory: %v, %v", entries, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			switch existing {
			case "empty":
				if len(entries) != 0 {
					t.Fatalf("unexpected residue: %v", entries)
				}
			case "other-version":
				data, err := os.ReadFile(filepath.Join(parent, "1", "main.exe"))
				if len(entries) != 1 || err != nil || string(data) != "MZ fake binary" {
					t.Fatalf("other version changed or residue left: %v, %v", entries, err)
				}
			case "empty-destination":
				children, err := os.ReadDir(dest)
				if len(entries) != 1 || err != nil || len(children) != 0 {
					t.Fatalf("existing empty destination changed or residue left: %v, %v", entries, err)
				}
			}
		})
	}
}

func TestMigrationRechecksRequiredBeforePlacement(t *testing.T) {
	a := newAdopter(t)
	s, _ := spec.Get("airsnip")
	s.Layout.Required = []string{"runtime.dll"}
	src := filepath.Join(a.From, "src")
	a.From = src
	mkTree(t, src, s.Layout.Anchor, map[string]string{"runtime.dll": "library"})
	p, err := a.PlanFor(s, "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	// Rename without changing counts or bytes between planning and copying.
	if err := os.Rename(filepath.Join(src, "runtime.dll"), filepath.Join(src, "other.dll")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.PlanFor(s, "1.0.0"); err == nil || !strings.Contains(err.Error(), "runtime.dll") {
		t.Fatalf("source layout not checked: %v", err)
	}
	if err := a.place(s, p, &ledger.OwnLedger{}); err == nil || !strings.Contains(err.Error(), "runtime.dll") {
		t.Fatalf("copied layout not checked: %v", err)
	}
	if _, err := os.Stat(p.To); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed migration left destination: %v", err)
	}
	book, err := ledger.ReadOwnLedger(a.OwnRoot)
	if err != nil || len(book.Entries) != 0 {
		t.Fatalf("failed migration changed ledger: %+v, %v", book, err)
	}
}
