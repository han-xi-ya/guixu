package dataroot

import (
	"os"
	"path/filepath"
	"testing"
)

// 落位契约是"只留归墟"之后**唯一的软件落位形状**，所以它的拼法必须钉住：
// 一处拼错，接管写进去的目录与界面读出来的目录就对不上，
// 而那时旧实现的账已经不在了，没得对照。

func TestContractPaths(t *testing.T) {
	root := filepath.Join("X:\\", "home")
	for _, tc := range []struct {
		name string
		got  string
		want string
	}{
		{"versions", VersionsDirIn(root), filepath.Join(root, "versions")},
		{"software", SoftwareDirIn(root, "x"), filepath.Join(root, "versions", "x")},
		{"version", VersionDirIn(root, "x", "1.2.3"), filepath.Join(root, "versions", "x", "1.2.3")},
	} {
		if tc.got != tc.want {
			t.Errorf("%s 拼法=%s，期望 %s", tc.name, tc.got, tc.want)
		}
	}
}

// 默认根的兜底：怎么落都必须是绝对可写的地方，不许退化出相对怪路径。
func TestRootNeverEmpty(t *testing.T) {
	t.Setenv("APPDATA", "")
	t.Setenv("GUIXU_DATA_ROOT", "")
	if r := Root(); r == "" || r == "guixu" {
		t.Errorf("无环境提示时数据根退化成 %q —— 应该落到一个绝对可写的地方", r)
	}
	if !filepath.IsAbs(Root()) {
		t.Errorf("数据根必须是绝对路径：%s", Root())
	}
}

// 解析链两级各自的位：GUIXU_DATA_ROOT 覆盖即家；无覆盖时同级 guixudata 自动建。
func TestRootResolutionChain(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "chosen")
	t.Setenv("GUIXU_DATA_ROOT", dir)
	if Root() != filepath.Clean(dir) {
		t.Fatalf("环境变量覆盖没生效：%s ≠ %s", Root(), dir)
	}
	t.Setenv("GUIXU_DATA_ROOT", "")
	// bind 优先级最高（同包直注 startupBinding，测后还原）。
	prev := startupBinding
	startupBinding = filepath.Join(t.TempDir(), "bound")
	defer func() { startupBinding = prev }()
	if Root() != startupBinding {
		t.Fatalf("绑定压过一切失败：%s ≠ %s", Root(), startupBinding)
	}
	startupBinding = ""
	defer func() { startupBinding = prev }()
	// 无绑定无 env：落到 exe 同级定名目录（测试里=测试二进制旁，自动建）。
	r := autoRoot()
	if filepath.Base(r) != SiblingDirName || !filepath.IsAbs(r) {
		t.Fatalf("同级自动安家落点不对：%s", r)
	}
	if st, err := os.Stat(r); err != nil || !st.IsDir() {
		t.Fatalf("同级数据目录没被建出来：%v", err)
	}
}
