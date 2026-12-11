package spec

import (
	"testing"

	"guixu/internal/artifact"
)

// Argus 的判据：把上游 v0.8.0 实测的资产形状与红线钉死 ——
// 只装带官方摘要的便携单文件 exe，安装器与 arm64 永不入闸。

func TestArgusSpecRegistered(t *testing.T) {
	s, ok := Get("argus")
	if !ok {
		t.Fatal("argus 的 spec 没有登记到目录单源")
	}
	if err := Validate(s); err != nil {
		t.Fatalf("Validate 不过：%v", err)
	}
	if c := CatalogFor("argus"); len(c) != 1 || c[0].NameCN != s.NameCN || c[0].Category != s.Category {
		t.Errorf("目录条目与 spec 本体不同步：%+v", c)
	}
}

func TestArgusSpecFacts(t *testing.T) {
	s, ok := Get("argus")
	if !ok {
		t.Fatal("argus 未登记")
	}
	if s.Source.Kind != "Github" || s.Source.Owner != "Ray-lea" || s.Source.Name != "Argus" {
		t.Errorf("来源不对：%+v", s.Source)
	}
	// 便携版资产名 Argus_0.8.0_x64.exe 的形状（上游 release 实测）。
	if s.Asset.Pattern != "Argus_{version}_x64.exe" || s.Asset.Kind != "bareExe" {
		t.Errorf("资产规则不对：%+v", s.Asset)
	}
	// 落位与进程：单文件便携归一到 argus.exe。
	if s.Layout.TreePrefix != "argus" || s.Layout.Anchor != "argus.exe" {
		t.Errorf("落位不对：%+v", s.Layout)
	}
	if s.Process.Exe != "argus.exe" {
		t.Errorf("进程 exe 不对：%q", s.Process.Exe)
	}
	if !s.Quirks.SingleFileImport {
		t.Error("单文件便携导入位丢了 —— 链接导入会按目录形态处理")
	}
	// 红线：只装带官方摘要的包；标签只认纯三段 semver。
	if !s.Update.RequireOfficialDigest {
		t.Error("require_official_digest 被丢了 —— 无摘要安装的闸门不在这家了")
	}
	if s.Update.TagGlob != "v*.*.*" {
		t.Errorf("标签过滤不对：%q", s.Update.TagGlob)
	}
	// 没实证过的通道一律留空：无信使、无窗类、无动作。
	if s.Process.Mutex != "" || s.Process.WindowClass != "" || s.Process.Messenger != "" {
		t.Errorf("Argus 没有实证过的进程通道声明：%+v", s.Process)
	}
	if len(s.Actions) != 0 {
		t.Errorf("Argus 不该声明可编程动作：%+v", s.Actions)
	}
}

// TestArgusAssetPatternExcludesInstaller 用引擎同款匹配器验证收紧后的匹配式：
// 展开版本号后只命中便携 exe，绝不命中 -setup 安装器或 arm64 版。
func TestArgusAssetPatternExcludesInstaller(t *testing.T) {
	pattern := "Argus_0.8.0_x64.exe" // {version} 按 v0.8.0 归一化展开。
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"Argus_0.8.0_x64.exe", true},        // 便携版，唯一可装档。
		{"Argus_0.8.0_x64-setup.exe", false}, // 安装器，红线排除。
		{"Argus_0.8.0_arm64.exe", false},     // 本仓只托管 x64。
		{"Argus_0.8.0_arm64-setup.exe", false},
		{"SHA256SUMS.txt", false},
		{"latest.json", false},
	} {
		got, err := artifact.Match(pattern, tc.name)
		if err != nil {
			t.Fatalf("匹配器对 %q 报错：%v", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("匹配式 %q 对 %q 命中=%v，期望 %v", pattern, tc.name, got, tc.want)
		}
	}
}
