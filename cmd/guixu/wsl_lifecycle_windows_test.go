package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestWslLifecycleTarget(t *testing.T) {
	base := t.TempDir()
	id := "Ubuntu"
	got, err := lifecycleTarget(base, id)
	if err != nil || got != filepath.Join(base, id) {
		t.Fatalf("target=%q err=%v", got, err)
	}
	if _, err = os.Stat(got); !os.IsNotExist(err) {
		t.Fatalf("preview created directory: %v", err)
	}
	if err = os.Mkdir(got, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(got, "existing"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{base, `C:\safe\..\elsewhere`, `\\server\share`, `\\?\C:\outside`, `D:relative`, `C:\bad:stream`} {
		if _, err = lifecycleTarget(bad, id); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestWslLifecycleRejectUnknownIntent(t *testing.T) {
	_, err := (lifecycleAction{kind: "--shutdown"}).execute(context.Background())
	if err == nil {
		t.Fatal("unknown action accepted")
	}
}

func TestWslLifecycleDecode(t *testing.T) {
	if got := lifecycleDecode([]byte{0xff, 0xfe, 0x89, 0x5b, 0xc5, 0x88, 13, 0, 10, 0}); got != "安装" {
		t.Fatalf("%q", got)
	}
}
