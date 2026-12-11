package migrate

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// mkTree 在 dir 下造一份带锚点的假落位，返回文件数与字节数。
func mkTree(t *testing.T, dir string, anchor string, extra map[string]string) (int, int64) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := 0
	var bytes int64
	write := func(rel, content string) {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		files++
		bytes += int64(len(content))
	}
	write(anchor, "MZ fake binary")
	for rel, content := range extra {
		write(rel, content)
	}
	return files, bytes
}

func newAdopter(t *testing.T) *Mover {
	t.Helper()
	return &Mover{
		OwnRoot: t.TempDir(),
		From:    t.TempDir(),
		Now:     func() time.Time { return time.Date(2026, 12, 8, 19, 0, 0, 0, time.Local) },
	}
}
