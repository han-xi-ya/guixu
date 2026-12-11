package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNanaCacheCancelAndRetry(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "target.msixbundle")
	if err := os.WriteFile(path, []byte("previous"), 0600); err != nil {
		t.Fatal(err)
	}
	r := nanaRelease{size: 6, digest: fmt.Sprintf("%x", sha256.Sum256([]byte("abcdef")))}
	for _, abort := range []bool{true, false} {
		ctx, cancel := context.WithCancel(context.Background())
		var counts []int64
		err := nanaStore(ctx, path, r, io.MultiReader(strings.NewReader("abc"), strings.NewReader("def")), func(n, total int64) {
			if total != 6 {
				t.Errorf("wrong total: %d", total)
			}
			counts = append(counts, n)
			if abort {
				cancel()
			}
		})
		cancel()
		if len(counts) == 0 || counts[0] != 3 {
			t.Fatal(counts)
		}
		want := "abcdef"
		if abort {
			want = "previous"
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		} else if err != nil || counts[len(counts)-1] != 6 {
			t.Fatal(counts, err)
		}
		b, e := os.ReadFile(path)
		if e != nil || string(b) != want {
			t.Fatal(string(b), e)
		}
		files, e := os.ReadDir(dir)
		if e != nil || len(files) != 1 {
			t.Fatal(files, e)
		}
	}
}
