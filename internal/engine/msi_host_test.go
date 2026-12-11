package engine

import (
	"os"
	"path/filepath"
	"testing"
)

// msiImageRoot 认形不猜形：WiX 标准（PFiles\唯一产品目录）、退化（根下唯一目录）
// 都要认；歧义形状必须交空串给上层拒装——宁缺勿错放。
func TestMsiImageRoot(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	img := t.TempDir()
	must(os.MkdirAll(filepath.Join(img, "PFiles", "keyviz"), 0o755))
	must(os.WriteFile(filepath.Join(img, "keyviz.msi"), []byte("管理映像副产品"), 0o600))
	if got := msiImageRoot(img); got != filepath.Join(img, "PFiles", "keyviz") {
		t.Fatalf("WiX PFiles 形状没认出来：%q", got)
	}

	img2 := t.TempDir()
	must(os.MkdirAll(filepath.Join(img2, "payload"), 0o755))
	if got := msiImageRoot(img2); got != filepath.Join(img2, "payload") {
		t.Fatalf("根下唯一目录的退化形状没认出来：%q", got)
	}

	img3 := t.TempDir()
	must(os.MkdirAll(filepath.Join(img3, "a"), 0o755))
	must(os.MkdirAll(filepath.Join(img3, "b"), 0o755))
	if got := msiImageRoot(img3); got != "" {
		t.Fatalf("并列多目录属歧义形状，必须拒认，实得 %q", got)
	}
}
