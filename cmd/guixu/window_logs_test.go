package main

import (
	"errors"
	"os"
	"testing"
	"time"
)

func TestWindowLogRetentionAcrossYearBoundary(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	now := time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC)
	for days := range 3 {
		if err := writeWindowEvent(root, now.AddDate(0, 0, -days), windowOpened); err != nil {
			t.Fatal(err)
		}
	}
	foreign := "other-2025-12-01.log"
	if err := root.WriteFile(foreign, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := pruneWindowLogs(root, now, 2); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{foreign, "guixu-window-2026-01-01.log", "guixu-window-2025-12-31.log"} {
		if _, err := root.Stat(name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := root.Stat("guixu-window-2025-12-30.log"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired log: %v", err)
	}
	data, err := root.ReadFile("guixu-window-2026-01-01.log")
	if err != nil || string(data) != "2026-01-01T00:01:00Z opened\n" {
		t.Fatalf("logged payload %q: %v", data, err)
	}
}
