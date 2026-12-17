package unpack

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type tarGzEntry struct {
	name, body string
	kind       byte
}

func makeTarGz(t *testing.T, entries []tarGzEntry, padding []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		kind := e.kind
		if kind == 0 {
			kind = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Typeflag: kind, Mode: 0o644, Size: int64(len(e.body))}
		if kind == tar.TypeLink || kind == tar.TypeSymlink {
			h.Linkname = "original.txt"
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.body != "" {
			if _, err := io.WriteString(tw, e.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := gz.Write(padding); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeTarGzFixture(t *testing.T, data []byte) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "pkg.tar.gz")
	if err := os.WriteFile(name, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestTarGzExtractsWrappedFiles(t *testing.T) {
	data := makeTarGz(t, []tarGzEntry{
		{name: "./", kind: tar.TypeDir},
		{name: "./app/bin/tool.exe", body: "MZ"},
		{name: "./app/bin/", kind: tar.TypeDir}, // 父目录可能在子文件之后才显式声明
		{name: `app\bin\helper.exe`, body: "helper"},
	}, make([]byte, 4096))
	dst := filepath.Join(t.TempDir(), "stage")
	st, err := TarGz(context.Background(), writeTarGzFixture(t, data), dst, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if *st != (Stat{Files: 2, Dirs: 1, Bytes: 8, TopDir: "app"}) {
		t.Fatalf("解包统计不符: %+v", st)
	}
	for name, want := range map[string]string{"tool.exe": "MZ", "helper.exe": "helper"} {
		got, err := os.ReadFile(filepath.Join(dst, "app", "bin", name))
		if err != nil || string(got) != want {
			t.Errorf("读取 %s: %q, %v", name, got, err)
		}
	}
}

func TestTarGzRejectsUnsafePaths(t *testing.T) {
	for _, name := range []string{
		"../outside.txt", `..\outside.txt`, "/absolute.txt", `C:\absolute.txt`,
		"folder/../relative.txt", "folder./note.txt", "folder /note.txt", "folder/ note.txt", "note.txt ",
		"note.txt:stream", "folder/AUX.txt", "folder/COM¹.log", "folder/CON .txt", "folder/LPT0.txt",
	} {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			outside := filepath.Join(parent, "outside.txt")
			if err := os.WriteFile(outside, []byte("original"), 0o644); err != nil {
				t.Fatal(err)
			}
			src := writeTarGzFixture(t, makeTarGz(t, []tarGzEntry{{name: name, body: "unexpected"}}, nil))
			st, err := TarGz(context.Background(), src, filepath.Join(parent, "stage"), DefaultLimits)
			if st != nil || err == nil || (!errors.Is(err, tar.ErrInsecurePath) && !strings.Contains(err.Error(), "路径")) {
				t.Fatalf("不安全路径未被拒绝: %+v, %v", st, err)
			}
			if got, err := os.ReadFile(outside); err != nil || string(got) != "original" {
				t.Fatalf("暂存目录外的文件被改动: %q, %v", got, err)
			}
		})
	}
}

func TestTarGzRejectsSpecialMembers(t *testing.T) {
	for _, kind := range []byte{tar.TypeSymlink, tar.TypeLink, tar.TypeFifo, tar.TypeChar, tar.TypeBlock} {
		t.Run(string(kind), func(t *testing.T) {
			src := writeTarGzFixture(t, makeTarGz(t, []tarGzEntry{
				{name: "original.txt", body: "original"},
				{name: "special", kind: kind},
			}, nil))
			dst := filepath.Join(t.TempDir(), "stage")
			if st, err := TarGz(context.Background(), src, dst, DefaultLimits); st != nil || err == nil {
				t.Fatalf("非常规条目未被拒绝: %+v, %v", st, err)
			}
			if _, err := os.Lstat(filepath.Join(dst, "special")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("非常规条目被创建或无法检查: %v", err)
			}
		})
	}
}

func TestTarGzRejectsCollidingPaths(t *testing.T) {
	for _, tc := range []struct{ first, second string }{
		{"file.txt", "file.txt"},
		{"file.txt", "FILE.txt"},
		{"Parent/first.txt", "parent/second.txt"},
		{"K/first.txt", "k/second.txt"},
		{"file.txt", "file.txt/child.txt"},
		{"parent/child.txt", "parent"},
	} {
		t.Run(tc.first+":"+tc.second, func(t *testing.T) {
			src := writeTarGzFixture(t, makeTarGz(t, []tarGzEntry{
				{name: tc.first, body: "original"},
				{name: tc.second, body: "replacement"},
			}, nil))
			dst := filepath.Join(t.TempDir(), "stage")
			st, err := TarGz(context.Background(), src, dst, DefaultLimits)
			if st != nil || err == nil || !strings.Contains(err.Error(), "重复或冲突") {
				t.Fatalf("冲突路径未被拒绝: %+v, %v", st, err)
			}
			if got, err := os.ReadFile(filepath.Join(dst, filepath.FromSlash(tc.first))); err != nil || string(got) != "original" {
				t.Fatalf("已有文件被覆盖: %q, %v", got, err)
			}
		})
	}
}

func TestTarGzBounds(t *testing.T) {
	files := []tarGzEntry{{name: "a.txt", body: "aa"}, {name: "b.txt", body: "bb"}}
	for _, tc := range []struct {
		name    string
		entries []tarGzEntry
		padding []byte
		limits  Limits
		want    string
	}{
		{name: "single", entries: files, limits: Limits{MaxFileBytes: 1}, want: "单文件"},
		{name: "total", entries: files, limits: Limits{MaxTotalBytes: 3}, want: "总量"},
		{name: "entries", entries: files, limits: Limits{MaxEntries: 1}, want: "条目数"},
		{name: "implicit dirs", entries: []tarGzEntry{{name: "a/b/c.txt"}}, limits: Limits{MaxEntries: 2}, want: "文件和目录数"},
		{name: "padding", entries: files, padding: make([]byte, 96<<10), limits: Limits{MaxEntries: 2}, want: "解压流"},
		{name: "trailing payload", entries: files, padding: []byte("unexpected"), want: "非零数据"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := writeTarGzFixture(t, makeTarGz(t, tc.entries, tc.padding))
			st, err := TarGz(context.Background(), src, filepath.Join(t.TempDir(), "stage"), tc.limits)
			if st != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("未按 %q 拒绝: %+v, %v", tc.want, st, err)
			}
		})
	}
}

func TestTarGzRejectsBrokenGzipTrailer(t *testing.T) {
	valid := makeTarGz(t, []tarGzEntry{{name: "tool.exe", body: "MZ"}}, nil)
	corrupt := bytes.Clone(valid)
	corrupt[len(corrupt)-8] ^= 1 // gzip 尾部 CRC32，tar 的结束块仍完整
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"truncated", valid[:len(valid)-1], io.ErrUnexpectedEOF},
		{"checksum", corrupt, gzip.ErrChecksum},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := TarGz(context.Background(), writeTarGzFixture(t, tc.data), filepath.Join(t.TempDir(), "stage"), DefaultLimits)
			if st != nil || !errors.Is(err, tc.want) {
				t.Fatalf("gzip 尾部损坏未被拒绝: %+v, %v", st, err)
			}
		})
	}
}

func TestTarGzRejectsConcatenatedGzip(t *testing.T) {
	valid := makeTarGz(t, []tarGzEntry{{name: "tool.exe", body: "MZ"}}, nil)
	var empty bytes.Buffer
	if err := gzip.NewWriter(&empty).Close(); err != nil {
		t.Fatal(err)
	}
	src := writeTarGzFixture(t, append(valid, empty.Bytes()...))
	st, err := TarGz(context.Background(), src, filepath.Join(t.TempDir(), "stage"), DefaultLimits)
	if st != nil || err == nil || !strings.Contains(err.Error(), "多余数据") {
		t.Fatalf("附加的空 gzip 成员未被拒绝: %+v, %v", st, err)
	}
}

func TestTarGzCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	src := writeTarGzFixture(t, makeTarGz(t, []tarGzEntry{{name: "tool.exe", body: "MZ"}}, nil))
	st, err := TarGz(ctx, src, filepath.Join(t.TempDir(), "stage"), DefaultLimits)
	if st != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("取消未生效: %+v, %v", st, err)
	}
}
