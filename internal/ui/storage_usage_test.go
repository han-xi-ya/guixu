package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestMeasureStorageGroupsOwnNestedVersions(t *testing.T) {
	root := t.TempDir()
	for _, file := range []string{"versions/tool/1/exe", "versions/tool/2/exe", "state/account"} {
		path := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := measureStorage(context.Background(), root)
	if r.err != nil || len(r.rows) != 2 || r.rows[0].name != "versions" || r.rows[0].bytes != 6 || r.rows[0].files != 2 || r.rows[0].partial {
		t.Fatalf("unexpected report: %+v", r)
	}
	if len(r.software) != 1 {
		t.Fatalf("software groups: %+v", r.software)
	}
	s := r.software[0]
	if s.name != "tool" || s.bytes != 6 || len(s.versions) != 2 || s.versions[0] != "1" || s.versions[1] != "2" {
		t.Fatalf("software detail: %+v", s)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, row := range measureStorage(ctx, root).rows {
		if !row.partial {
			t.Fatalf("canceled row marked complete: %+v", row)
		}
	}
}

func TestMeasureFeatureData(t *testing.T) {
	root := t.TempDir()
	for name, text := range map[string]string{
		"piik/client.json": "{}", "piik/logs/today.log": "line", "wechat/photo.jpg": "photo",
		"fileshare/inbox/upload.txt": "upload",
	} {
		path := filepath.Join(root, "data", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := measureStorage(context.Background(), root)
	if r.err != nil {
		t.Fatal(r.err)
	}
	for _, want := range []storageUsage{{name: "data", bytes: 17, files: 4}, {name: "piik", bytes: 6, files: 2}, {name: "wechat", bytes: 5, files: 1}, {name: "fileshare", bytes: 6, files: 1}} {
		rows := r.data
		if want.name == "data" {
			rows = r.rows
		}
		if got, ok := storageSizeOf(rows, want.name); !ok || got != want {
			t.Errorf("%s: got %+v, want %+v", want.name, got, want)
		}
	}
}
