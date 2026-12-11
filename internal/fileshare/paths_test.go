package fileshare

import (
	"path/filepath"
	"runtime"
	"testing"
)

// windowsCase 让断言按当前 OS 的路径形态给出期望（本仓只在 Windows 上跑产品，
// 测试保持可移植纯粹为了不假红）。
func windowsCase() bool { return runtime.GOOS == "windows" }

func TestResolveIn(t *testing.T) {
	root := filepath.Join(t.TempDir(), "share")
	tests := []struct {
		name    string
		raw     string
		wantOK  bool
		wantEnd string // 期望的根内相对尾巴（斜杠口径）
	}{
		{"空路径即根", "", true, ""},
		{"斜杠即根", "/", true, ""},
		{"普通文件", "notes/a.txt", true, "notes/a.txt"},
		{"根起点", "/notes/a.txt", true, "notes/a.txt"},
		{"反斜杠归一", `notes\a.txt`, true, "notes/a.txt"},
		{"单点段", "./a", true, "a"},
		{"点开头文件名", ".hidden-ok", true, ".hidden-ok"}, // IsLocal 只管段 ".."，不管隐藏名
		{"上跳一段", "..", false, ""},
		{"上跳两段", "../..", false, ""},
		{"先下后上逃逸", "a/../../evil", false, ""},
		{"根上跳绝对", "/../evil", false, ""},
		{"反斜杠上跳", `a\..\..\evil`, false, ""},
		{"URL 编码点未解码即字面名", "/%2e%2e/%2e%2e/evil", true, "%2e%2e/%2e%2e/evil"}, // net/url 已解码后真正的 ".." 见上；这里验字面百分号名不误伤
		{"盘符注入", "C:/Windows/win.ini", false, ""},
		{"备用数据流", "a.txt:hidden", false, ""},
		{"空字节", "a.txt\x00.png", false, ""},
		{"中段上跳后回巢", "a/../b", false, ""}, // 词法上安全，但一律拒绝，不给歧义留门缝
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveIn(root, tc.raw)
			if tc.wantOK {
				if err != nil {
					t.Fatalf("resolveIn(%q) 意外失败：%v", tc.raw, err)
				}
				if !pathWithin(root, got) {
					t.Fatalf("结果 %q 不在根 %q 内", got, root)
				}
				want := filepath.FromSlash(tc.wantEnd)
				rel, _ := filepath.Rel(root, got)
				if rel != want && !(rel == "." && want == "") {
					t.Fatalf("resolveIn(%q) = %q，期望根内 %q", tc.raw, rel, want)
				}
				return
			}
			if err == nil {
				t.Fatalf("resolveIn(%q) = %q，期望拒绝", tc.raw, got)
			}
		})
	}
}

func TestPathWithin(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "share", "dir")
	tests := []struct {
		root, target string
		want         bool
	}{
		{root, root, true},
		{root, filepath.Join(root, "a", "b"), true},
		{root, filepath.Join(filepath.Dir(root), "elsewhere"), false},
		{root, filepath.Clean(filepath.Join(root, "..")), false},
		{`C:\share`, `C:\share\sub`, true},
		{`C:\share`, `C:\shared\sub`, false},        // 前缀相同但不是目录边界
		{`C:\share`, `C:\SHARE\sub`, windowsCase()}, // Windows 折叠大小写
	}
	for _, tc := range tests {
		if got := pathWithin(filepath.FromSlash(tc.root), filepath.FromSlash(tc.target)); got != tc.want {
			t.Errorf("pathWithin(%q, %q) = %v, want %v", tc.root, tc.target, got, tc.want)
		}
	}
}

func TestTrimBaseName(t *testing.T) {
	tests := []struct{ in, want string }{
		{"report.pdf", "report.pdf"},
		{`C:\Users\me\Documents\report.pdf`, "report.pdf"},
		{"../../etc/passwd", "passwd"},
		{"evil.txt:hidden", "evil.txt_hidden"},
		{"bad<>|?*name", "bad_____name"},
		{"... ", "file"},
		{".", "file"},
		{"   ", "file"},
	}
	for _, tc := range tests {
		if got := trimBaseName(tc.in); got != tc.want {
			t.Errorf("trimBaseName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// 超长名收口且保留扩展名可辨识。
	long := trimBaseName(filepath.Base(string(make([]byte, 300))) + ".txt")
	if len(long) > 120 {
		t.Fatalf("trimBaseName 未截断超长名：%d 字节", len(long))
	}
}

func TestHumanBytes(t *testing.T) {
	tests := []struct {
		in   int64
		want string
	}{
		{0, "0 B"},
		{999, "999 B"},
		{1000, "1.0 KB"},
		{1536, "1.5 KB"},
		{2 << 30, "2.1 GB"},
		{5 << 20, "5.2 MB"},
	}
	for _, tc := range tests {
		if got := humanBytes(tc.in); got != tc.want {
			t.Errorf("humanBytes(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
