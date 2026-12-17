package engine

import (
	"fmt"
	"path/filepath"
	"strings"

	"guixu/internal/artifact"
	"guixu/internal/spec"
	"guixu/internal/unpack"
)

func hostedFormOK(s spec.Spec) error {
	switch strings.ToLower(s.Asset.Kind) {
	case "", "zip":
	case "bareexe", "msi", "rar":
		if !strings.EqualFold(filepath.Ext(s.Layout.Anchor), ".exe") {
			return fmt.Errorf("%s 的锚点必须是 .exe 文件：%q", s.Asset.Kind, s.Layout.Anchor)
		}
	default:
		return fmt.Errorf("%w：%q（仅支持 zip、bareExe、msi 和 rar）", unpack.ErrUnsupportedKind, s.Asset.Kind)
	}
	for _, name := range []string{s.ID, s.Layout.Anchor} {
		if !safeVersion(name) {
			return fmt.Errorf("不安全的落位名称：%q", name)
		}
	}
	return nil
}

// msiAlternative 只用于指出上游实际提供的安装器，不返回可安装资产。
type msiAlternative struct{ name, pattern string }

func (e msiAlternative) Error() string {
	return fmt.Sprintf("未找到匹配 %q 的便携 ZIP；%s 是 MSI 安装器，不能替代便携包", e.pattern, e.name)
}

// hostedAssetExt 从声明形态推期望资产扩展名（匹配式自带时以式为准）。
func hostedAssetExt(kind string) string {
	switch strings.ToLower(kind) {
	case "bareexe":
		return ".exe"
	case "msi":
		return ".msi"
	case "rar":
		return ".rar"
	default:
		return ".zip"
	}
}

// 安装和版本表共用此闸；旧命名仅在主匹配式零命中时启用。
func pickHosted(s spec.Spec, r artifact.Release, preferred string) (artifact.Asset, error) {
	if !safeVersion(NormalizeVersion(r.TagName)) {
		return artifact.Asset{}, fmt.Errorf("不安全的版本号：%q", r.TagName)
	}
	if pattern := s.Update.TagGlob; pattern != "" {
		ok, err := artifact.Match(pattern, r.TagName)
		if err != nil {
			return artifact.Asset{}, err
		}
		if !ok {
			return artifact.Asset{}, fmt.Errorf("发布标签 %q 不符合 %q", r.TagName, pattern)
		}
	}
	ext := hostedAssetExt(s.Asset.Kind)
	for i, pattern := range [...]string{preferred, s.Asset.Pattern, s.Asset.LegacyPattern} {
		if pattern == "" {
			continue
		}
		pattern = strings.ReplaceAll(pattern, "{version}", NormalizeVersion(r.TagName))
		// 匹配式自身带扩展名时以它为准（如 msi 家的 legacy 便携 ZIP），否则按 kind 推。
		want := ext
		if e := strings.ToLower(filepath.Ext(pattern)); e != "" {
			want = e
		}
		var found *artifact.Asset
		for j := range r.Assets {
			a := &r.Assets[j]
			ok, err := artifact.Match(pattern, a.Name)
			if err != nil {
				return artifact.Asset{}, err
			}
			if !ok {
				continue
			}
			if found != nil {
				return artifact.Asset{}, fmt.Errorf("匹配式 %q 命中多个资产：%q、%q", pattern, found.Name, a.Name)
			}
			found = a
		}
		if found == nil {
			continue
		}
		if !safeVersion(found.Name) || !strings.EqualFold(filepath.Ext(found.Name), want) {
			return artifact.Asset{}, fmt.Errorf("资产 %q 不是安全的 %s 文件名", found.Name, want)
		}
		if strings.TrimSpace(found.URL) == "" {
			return artifact.Asset{}, fmt.Errorf("资产 %q 没有下载地址", found.Name)
		}
		if i == 0 {
			if _, err := officialDigest(s, *found); err != nil {
				continue // Prefer the smaller package only when it can be verified.
			}
		}
		return *found, nil
	}
	// kind 为 zip 的家看到 MSI 才值得专门提示"上游只发了安装器"；
	// msi 家（自己就走管理安装）不适用这句。
	if ext == ".zip" {
		var msi string
		for _, a := range r.Assets {
			if strings.EqualFold(filepath.Ext(a.Name), ".msi") {
				if msi == "" {
					msi = a.Name
				}
				if archOf(a.Name) == "x64" {
					msi = a.Name
					break
				}
			}
		}
		if msi != "" {
			return artifact.Asset{}, msiAlternative{msi, strings.ReplaceAll(s.Asset.Pattern, "{version}", NormalizeVersion(r.TagName))}
		}
	}
	return artifact.Asset{}, fmt.Errorf("发布 %q 没有符合声明匹配式 %q 的资产", r.TagName, s.Asset.Pattern)
}
