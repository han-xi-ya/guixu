//go:build windows

package taskbartb

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestEmbeddedExeBytes 钉死"带出去的正是机主给的那一份"：字节固定纪律。
func TestEmbeddedExeBytes(t *testing.T) {
	const wantSHA = "8050e3849ab773dde4cc6905949bb5f0ac8730ac4426eed4e52a84085f1b3809"
	if got := EmbeddedSHA256(); got != wantSHA {
		t.Fatalf("嵌入字节摘要与机主提供的 TaskbarTB.exe 不符：got %s want %s", got, wantSHA)
	}
	if EmbeddedBytes() != 291256 {
		t.Fatalf("嵌入字节体积变了：%d（应为 291256）", EmbeddedBytes())
	}
}

// TestExtractIdempotent：首次释放落位；再调时字节一致就**不重写**（mtime 不动），
// 目录里也不留临时文件。
func TestExtractIdempotent(t *testing.T) {
	root := t.TempDir()
	path, err := Extract(root)
	if err != nil {
		t.Fatalf("首次释放失败：%v", err)
	}
	if want := filepath.Join(root, "versions", "taskbartb", "1.52.0.0", "TaskbarTB.exe"); path != want {
		t.Fatalf("落点不对：got %s want %s", path, want)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读回失败：%v", err)
	}
	if !bytes.Equal(got, exe) {
		t.Fatal("释放出的字节与嵌入字节不一致")
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil { // 把 mtime 拨旧，重写与否在任何时间粒度下都露得出来
		t.Fatal(err)
	}
	again, err := Extract(root)
	if err != nil {
		t.Fatalf("重复释放失败：%v", err)
	}
	if again != path {
		t.Fatalf("重复释放路径漂移：%s != %s", again, path)
	}
	info2, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info2.ModTime().Equal(old) {
		t.Fatalf("字节一致却重写了：mtime %v → %v", old, info2.ModTime())
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("释放目录里混进了别的东西（%d 项）：%v", len(entries), entries)
	}
}

// TestExtractRepairsTamper：文件被改动过 → 重写成嵌入字节；文件缺失 → 补上。
func TestExtractRepairsTamper(t *testing.T) {
	root := t.TempDir()
	path, err := Extract(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("被篡改的字节"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Extract(root); err != nil {
		t.Fatalf("修复释放失败：%v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, exe) {
		t.Fatal("篡改没被修复回嵌入字节")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := Extract(root); err != nil {
		t.Fatalf("补释放失败：%v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("删掉后没补回来：%v", err)
	}
}
