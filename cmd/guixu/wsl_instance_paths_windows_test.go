package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
)

func TestInstancePathPickerNativeChoices(t *testing.T) {
	d, err := app.NewDriver(app.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	base := t.TempDir()
	for _, tt := range []struct {
		op, name       string
		directory, bad bool
	}{
		{"导入 tar", "root.TAR", false, false},
		{"导入 VHDX", "root.tar", false, true},
		{"导出 VHDX", "root.VHDX", false, false},
		{"导出 tar.gz", "backup.TAR.GZ", false, false},
		{"导入 tar.gz", "root.tar.gz", false, false},
		{"导出 tar.gz", "root.gz", false, true},
		{"克隆", "backup.tar", false, false},
		{"移动", "New.Distro", true, false},
		{"导入 tar", ".", true, true},
	} {
		form := instancePlan{op: tt.op}
		want := filepath.Join(base, tt.name)
		if form.importing() && !tt.directory {
			err = d.QueueOpenFiles([]string{want}, nil)
		} else {
			err = d.QueueSaveFile(want, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		got, err := pickInstancePath(form, tt.directory)
		if (err != nil) != tt.bad || (!tt.bad && got != want) {
			t.Errorf("%s %s: got %q, %v", tt.op, tt.name, got, err)
		}
		if tt.directory && !tt.bad {
			if _, err := os.Lstat(want); !os.IsNotExist(err) {
				t.Errorf("picker created target: %v", err)
			}
		}
	}
}

func TestInstancePathPickerCancelAndOverlap(t *testing.T) {
	var picker instancePathPicker
	posts := make(chan func(), 2)
	post := func(f func()) { posts <- f }
	value := "original.tar"
	apply := func(path string, err error) { value = path }
	picker.start(post, func() (string, error) { return "", app.ErrCanceled }, apply)
	// Even after the native callback, the picker stays locked until the UI
	// handles it; a second click must not enqueue another native request.
	next := func() (string, error) { return "other.tar", nil }
	runUI := func() func() {
		t.Helper()
		select {
		case f := <-posts:
			return f
		case <-time.After(2 * time.Second):
			t.Fatal("missing UI callback")
			return nil
		}
	}
	finish := runUI()
	picker.start(post, func() (string, error) { t.Error("overlapping picker"); return next() }, apply)
	finish()
	if picker.busy || value != "original.tar" {
		t.Fatalf("cancel: busy=%t, value=%q", picker.busy, value)
	}
	picker.start(post, next, apply)
	runUI()()
	if picker.busy || value != "other.tar" {
		t.Fatalf("next click: busy=%t, value=%q", picker.busy, value)
	}
}
