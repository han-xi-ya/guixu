package unpack

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 三道闸必须**各自证明自己拦得住**（红线 D8）：
// ZipSlip、炸弹（条目数/单文件/总量）、非常规条目；再加两条契约：
// 目标必须空目录、包装层上提后锚点落在根。

func mkZip(t *testing.T, entries map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	names := make([]string, 0, len(entries))
	for n := range entries {
		names = append(names, n)
	}
	for i := 1; i < len(names); i++ {
		for j := i; j > 0 && names[j] < names[j-1]; j-- {
			names[j], names[j-1] = names[j-1], names[j]
		}
	}
	for _, n := range names {
		f, err := w.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(entries[n])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "pkg.zip")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func mkZipRaw(t *testing.T, files []*zip.FileHeader, content map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, fh := range files {
		f, err := w.CreateHeader(fh)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(content[fh.Name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "raw.zip")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestZipBasics(t *testing.T) {
	src := mkZip(t, map[string]string{"app/app.exe": "MZ", "app/data/note.txt": "hi"})
	dst := filepath.Join(t.TempDir(), "out")
	st, err := Zip(src, dst, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if st.Files != 2 || st.Bytes != int64(len("MZ")+len("hi")) {
		t.Errorf("规模不对：%+v", st)
	}
	if st.TopDir != "app" {
		t.Errorf("唯一包装层没识别出来：%q", st.TopDir)
	}
	b, err := os.ReadFile(filepath.Join(dst, "app", "data", "note.txt"))
	if err != nil || string(b) != "hi" {
		t.Errorf("深层文件内容不对: %q %v", string(b), err)
	}
}

// 反斜杠分隔的目录条目（Windows 打包工具常见）必须落成真正的目录，
// 不能因为 Go 只认 `/` 结尾就把目录条目当文件，导致后续子目录创建失败。
func TestZipBackslashDirectories(t *testing.T) {
	files := []*zip.FileHeader{
		{Name: "app\\sub\\", Method: zip.Store},
		{Name: "app\\sub\\deep\\", Method: zip.Store},
		{Name: "app\\sub\\deep\\note.txt", Method: zip.Store},
	}
	src := mkZipRaw(t, files, map[string]string{"app\\sub\\deep\\note.txt": "hi"})
	dst := filepath.Join(t.TempDir(), "out")
	if _, err := Zip(src, dst, DefaultLimits); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(dst, "app", "sub", "deep")); err != nil || !fi.IsDir() {
		t.Fatalf("反斜杠目录条目没落成目录: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dst, "app", "sub", "deep", "note.txt")); err != nil || string(b) != "hi" {
		t.Fatalf("深层文件缺失: %q %v", string(b), err)
	}
}

// 突变：条目往上跳 ⇒ 必须拒，且目录外不许出现任何文件。
func TestZipRejectsSlip(t *testing.T) {
	for _, name := range []string{"../evil.txt", "..\\evil2.txt", "/abs/evil3.txt", "a/../../evil4.txt"} {
		dst := filepath.Join(t.TempDir(), "out")
		src := mkZipRaw(t, []*zip.FileHeader{{Name: name, Method: zip.Store}},
			map[string]string{name: "escape"})
		if _, err := Zip(src, dst, DefaultLimits); err == nil {
			t.Errorf("条目 %q 被放过了（ZipSlip）", name)
			continue
		} else if !strings.Contains(err.Error(), "ZipSlip") {
			t.Errorf("条目 %q 的报错没说是 ZipSlip：%v", name, err)
		}
		for _, p := range []string{
			filepath.Join(filepath.Dir(dst), "evil.txt"),
			filepath.Join(filepath.Dir(dst), "evil2.txt"),
			filepath.Join(filepath.Dir(dst), "evil4.txt"),
			filepath.Join(filepath.Dir(filepath.Dir(dst)), "evil3.txt"),
			"/abs/evil3.txt", string(filepath.Separator) + "abs" + string(filepath.Separator) + "evil3.txt",
		} {
			if _, err := os.Stat(p); err == nil {
				t.Errorf("条目 %q 逃出去了：%s", name, p)
			}
		}
	}
}

// 突变：条目数超上限 ⇒ 根本不开始解。
func TestZipRejectsTooManyEntries(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for i := 0; i < 12; i++ {
		f, _ := w.Create("f" + string(rune('a'+i)) + ".txt")
		f.Write([]byte("x"))
	}
	w.Close()
	src := filepath.Join(t.TempDir(), "many.zip")
	os.WriteFile(src, buf.Bytes(), 0o644)

	dst := filepath.Join(t.TempDir(), "out")
	if _, err := Zip(src, dst, Limits{MaxEntries: 5, MaxFileBytes: 1 << 20, MaxTotalBytes: 1 << 20}); err == nil {
		t.Fatal("条目数超限还解了")
	}
	// 拒解之后目录必须还是空的（不许铺一半）
	if entries, derr := os.ReadDir(dst); derr == nil && len(entries) > 0 {
		t.Errorf("拒解却留下了半堆文件：%d 项", len(entries))
	}
}

// 突变：实写字节超过单文件上限 ⇒ 拒（声明值可以伪造，所以按实写判）。
func TestZipRejectsOversizedFile(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "out")
	src := mkZip(t, map[string]string{"big.bin": strings.Repeat("A", 5000)})
	_, err := Zip(src, dst, Limits{MaxFileBytes: 100, MaxTotalBytes: 1 << 20, MaxEntries: 100})
	if err == nil {
		t.Fatal("超大单文件没拦")
	}
	if !strings.Contains(err.Error(), "上限") {
		t.Errorf("错误没说是尺寸闸：%v", err)
	}
}

// 突变：zip 的中央目录里**谎报**解压后大小 ⇒ 必须在动手之前就拒。
//
// 为什么要点字节而不是用标准库写：archive/zip 的 Writer 会按实际写入重算
// 尺寸字段，**造不出谎报的包**。而真实攻击面恰恰是伪造的中央目录 ——
// 所以这里直接改二进制：把 `PK\x01\x02` 头里偏移 24 的 uncompressed size
// 改成 1 GiB。这才算真的验了那道闸（红线 D8：判据要验到"错在哪一维"）。
func TestZipRejectsDeclaredBomb(t *testing.T) {
	src := mkZip(t, map[string]string{"a.txt": "tiny"})
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	patched := false
	for i := 0; i+28 <= len(raw); i++ {
		if raw[i] == 'P' && raw[i+1] == 'K' && raw[i+2] == 0x01 && raw[i+3] == 0x02 {
			le := uint32(1 << 30)
			raw[i+24] = byte(le)
			raw[i+25] = byte(le >> 8)
			raw[i+26] = byte(le >> 16)
			raw[i+27] = byte(le >> 24)
			patched = true
			break
		}
	}
	if !patched {
		t.Fatal("没找到中央目录头，这条突变没做成")
	}
	bomb := filepath.Join(t.TempDir(), "bomb.zip")
	if err := os.WriteFile(bomb, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "out")
	_, err = Zip(bomb, dst, Limits{MaxFileBytes: 1 << 30, MaxTotalBytes: 1 << 20, MaxEntries: 100})
	if err == nil || !strings.Contains(err.Error(), "炸弹") {
		t.Fatalf("谎报的解压总量没被按炸弹拒掉：%v", err)
	}
	if entries, derr := os.ReadDir(dst); derr == nil && len(entries) > 0 {
		t.Errorf("拒解却铺了文件：%d 项", len(entries))
	}
}

// 突变：符号链接条目 ⇒ 拒（落位里只许常规文件与目录）。
func TestZipRejectsSymlink(t *testing.T) {
	fh := &zip.FileHeader{Name: "link", Method: zip.Store}
	fh.SetMode(os.ModeSymlink | 0o755)
	src := mkZipRaw(t, []*zip.FileHeader{fh}, map[string]string{"link": "/etc/passwd"})
	dst := filepath.Join(t.TempDir(), "out")
	if _, err := Zip(src, dst, DefaultLimits); err == nil {
		t.Fatal("符号链接条目被放进落位了")
	}
}

// 契约：目标非空目录 ⇒ 拒绝往里叠着解。
func TestZipRefusesNonEmptyTarget(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "out")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "已存在.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := mkZip(t, map[string]string{"new.txt": "y"})
	_, err := Zip(src, dst, DefaultLimits)
	if err == nil || !strings.Contains(err.Error(), "不是空目录") {
		t.Fatalf("往非空目录里解包应该被拒，实际: %v", err)
	}
}

func TestZipRejectsGarbageFile(t *testing.T) {
	src := filepath.Join(t.TempDir(), "not-a-zip.zip")
	if err := os.WriteFile(src, []byte("这是一段随机文本"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Zip(src, filepath.Join(t.TempDir(), "out"), DefaultLimits); err == nil {
		t.Fatal("不是 zip 却解成功了")
	}
}

// 契约：只有"唯一一层包装目录"才上提；有平级文件时不动。
func TestPromoteWrapper(t *testing.T) {
	// 情形一：整包被一个目录包着
	dir := filepath.Join(t.TempDir(), "a")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "app.exe"), []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	w, err := PromoteWrapper(dir)
	if err != nil || w != "sub" {
		t.Fatalf("上提失败: %q %v", w, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "app.exe")); err != nil {
		t.Errorf("上提后锚点不在根：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sub")); !os.IsNotExist(err) {
		t.Error("空包装层没删掉")
	}
	// 二次调用应是 no-op
	if w2, err := PromoteWrapper(dir); err != nil || w2 != "" {
		t.Errorf("第二次调用不该再上提: %q %v", w2, err)
	}

	// 情形二：包装层外还有平级文件 ⇒ 不动（此时上提会改变包结构）
	dir2 := filepath.Join(t.TempDir(), "b")
	for _, p := range []string{"sub/app.exe", "readme.txt"} {
		full := filepath.Join(dir2, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if w, err := PromoteWrapper(dir2); err != nil || w != "" {
		t.Errorf("有平级文件时不该上提: %q %v", w, err)
	}
}

// 契约：不支持的包形态要明说，不许"当成 zip 试一下"。
func TestUnsupportedKindIsExplicit(t *testing.T) {
	if ErrUnsupportedKind == nil || !errors.Is(ErrUnsupportedKind, ErrUnsupportedKind) {
		t.Fatal("哨兵错误没定义好")
	}
	// Zip 本身不接受 msi/rar —— 传进来不是 zip 就该报"读不出 zip"，
	// 而不是静默产出空目录（空目录会被上游当成装成功）。
	src := filepath.Join(t.TempDir(), "x.msi")
	if err := os.WriteFile(src, []byte("MSI 头"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Zip(src, filepath.Join(t.TempDir(), "out"), DefaultLimits)
	if err == nil {
		t.Fatalf("非 zip 被当成解开了：%+v", st)
	}
}
