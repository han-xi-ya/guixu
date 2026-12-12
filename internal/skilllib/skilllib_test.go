package skilllib

import (
	"os"
	"path/filepath"
	"testing"
)

// 用临时"源目录"走与 embed 相同的落盘路径（installFrom 是两条路的合体点）。
func filesOf(dir string) []skillFile {
	var out []skillFile
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() {
			sub := filesOf(filepath.Join(dir, e.Name()))
			for _, f := range sub {
				out = append(out, skillFile{e.Name() + "/" + f.rel, f.b})
			}
			continue
		}
		if e.Name() == manifestName {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			panic(err)
		}
		out = append(out, skillFile{e.Name(), b})
	}
	return out
}

func seedSrc(t *testing.T) (string, string) {
	t.Helper()
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "SKILL.md"), []byte("---\ndescription: 测试技能。\n---\n正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "ref"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "ref", "a.md"), []byte("A"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, n, err := hashDir(src)
	if err != nil || n != 2 {
		t.Fatalf("源哈希不对：%s %d %v", h, n, err)
	}
	return src, h
}

// frontField/isTrueish：frontmatter 声明位的解析口径——requires-mcp 决定
// 面板的"搭配 MCP"提示与组合安装，解析错一枚就漏提示。
func TestFrontField(t *testing.T) {
	md := []byte("---\nname: demo\nrequires-mcp: true\ndescription: \"带引号的说明：冒号: 也要保住。\"\n---\n正文\n")
	if got := frontField(md, "description"); got != "带引号的说明：冒号: 也要保住。" {
		t.Errorf("description 抠错：%q", got)
	}
	if !isTrueish(frontField(md, "requires-mcp")) {
		t.Error("requires-mcp: true 必须判真")
	}
	if isTrueish(frontField(md, "name")) {
		t.Error("name 的值不是布尔，不得判真")
	}
	for _, v := range []string{"TRUE", "yes", "1"} {
		if !isTrueish(v) {
			t.Errorf("%q 应判真", v)
		}
	}
	for _, v := range []string{"", "false", "no", "maybe"} {
		if isTrueish(v) {
			t.Errorf("%q 应判假", v)
		}
	}
	// 无 frontmatter / 缺键：一律空串，不炸
	if frontField([]byte("# 直接正文\n"), "description") != "" {
		t.Error("无 frontmatter 必须给空")
	}
	if frontField(md, "no-such-key") != "" {
		t.Error("缺键必须给空")
	}
}

func TestInstallCheckUninstall(t *testing.T) {
	src, h := seedSrc(t)
	root := t.TempDir()
	note, err := install("demo", h, filesOf(src), root)
	if err != nil || note != "已安装" {
		t.Fatalf("安装失败：%s %v", note, err)
	}
	st := Check(Skill{Name: "demo", Hash: h}, root)
	if !st.Installed || st.Updatable || st.Modified {
		t.Fatalf("装后状态不对：%+v", st)
	}
	// 幂等
	if note, err = install("demo", h, filesOf(src), root); err != nil || note != "已安装（无变化）" {
		t.Fatalf("幂等失败：%s %v", note, err)
	}
	// 库出新 → 可更新
	src2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(src2, "SKILL.md"), []byte("新版\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h2, _, _ := hashDir(src2)
	st = Check(Skill{Name: "demo", Hash: h2}, root)
	if !st.Updatable {
		t.Fatal("库内新版应标可更新")
	}
	// 机主手改落地档 → 拒覆盖、拒删、标改过
	if err := os.WriteFile(filepath.Join(root, "demo", "SKILL.md"), []byte("机主改的"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := install("demo", h2, filesOf(src2), root); err == nil {
		t.Fatal("手改过的必须拒覆盖")
	}
	if _, err := uninstall("demo", root); err == nil {
		t.Fatal("手改过的必须拒删除")
	}
	// 还原后卸载成功
	if _, err := install("demo", h, filesOf(src), root); err == nil {
		t.Fatal("改过的目录连还原安装都该拒（先人工处置）")
	}
	// 同名非归墟目录（无清单）不算装过、卸载不碰
	other := filepath.Join(root, "mine")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "SKILL.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if st := Check(Skill{Name: "mine", Hash: "zz"}, root); st.Installed {
		t.Fatal("无清单目录不得认领")
	}
}
