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
