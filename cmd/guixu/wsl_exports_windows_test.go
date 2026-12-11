package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWslExportsKeepEarlierResults(t *testing.T) {
	dir := t.TempDir()
	var history wslExports
	for _, name := range []string{"first.tar", "second.vhdx"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		history.record("Test", p)
	}
	if err := os.Rename(history[0].path, filepath.Join(dir, "moved.tar")); err != nil {
		t.Fatal(err)
	}
	history[0].refresh()
	if history[0].available || history[0].status != "已移走或删除" || !history[1].available {
		t.Fatal(history)
	}
	history.record("Another", history[1].path)
	if len(history) != 2 || history[1].distro != "Another" {
		t.Fatal(history)
	}
}
