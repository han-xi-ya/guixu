package migrate

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"guixu/internal/engine"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

var duplicateFileSuffix = regexp.MustCompile(` \(\d+\)$`)

// looseVersionRe 是文件名里没有匹配上资产式时，退一步找版本号形状的兜底。
var looseVersionRe = regexp.MustCompile(`(?i)(?:^|[^0-9a-z])v?([0-9]+(?:\.[0-9]+)+(?:[-+][0-9a-z.-]+)?)`)

// PreviewLocal binds confirmation to this exact source, destination and inventory.
func PreviewLocal(root, source, version string, s spec.Spec) (Plan, func() error, error) {
	if !filepath.IsAbs(source) {
		return Plan{}, nil, fmt.Errorf("请选择版本所在的绝对路径（文件或目录）")
	}
	source, err := filepath.EvalSymlinks(source)
	if err != nil {
		return Plan{}, nil, err
	}
	// 单文件便携形态：界面允许版本号留空，从文件名（官方资产命名）识别。
	if strings.TrimSpace(version) == "" {
		if info, statErr := os.Lstat(source); statErr == nil && info.Mode().IsRegular() && s.Quirks.SingleFileImport {
			version, err = versionFromFileName(s.Asset.Pattern, filepath.Base(source))
			if err != nil {
				return Plan{}, nil, err
			}
		}
	}
	v, err := engine.ParseVersion(version)
	if err != nil {
		return Plan{}, nil, err
	}
	if strings.TrimRight(v.Normalized, ". ") != v.Normalized || !filepath.IsLocal(v.Normalized) || strings.ContainsAny(v.Normalized, `/\:*?"<>|`) {
		return Plan{}, nil, fmt.Errorf("版本不能用作目录名：%q", version)
	}
	// Resolve the existing prefix even on first use, before the data root exists.
	resolved := root
	for {
		_, err = os.Lstat(resolved)
		if !os.IsNotExist(err) {
			break
		}
		next := filepath.Dir(resolved)
		if next == resolved {
			break
		}
		resolved = next
	}
	suffix, err := filepath.Rel(resolved, root)
	if err != nil {
		return Plan{}, nil, err
	}
	resolved, err = filepath.EvalSymlinks(resolved)
	if err != nil {
		return Plan{}, nil, err
	}
	resolved = filepath.Join(resolved, suffix)
	for _, pair := range [][2]string{{source, resolved}, {resolved, source}} {
		rel, e := filepath.Rel(pair[0], pair[1])
		if e == nil && (rel == "." || filepath.IsLocal(rel)) {
			return Plan{}, nil, fmt.Errorf("源目录与归墟数据目录不能重叠")
		}
	}
	mover := Mover{OwnRoot: root, From: source}
	p, err := mover.PlanFor(s, v.Normalized)
	if err != nil {
		return Plan{}, nil, err
	}
	return *p, func() error {
		return ledger.WithOwnWrite(root, func(book *ledger.OwnLedger) error {
			return mover.place(s, p, book)
		})
	}, nil
}

// versionFromFileName 从官方资产文件名识别版本号：先按 spec 资产式
// （{version} 位）精确套，套不上再按版本号形状兜底；浏览器重复下载的
// “ (1)”后缀先剥掉。认不出就如实报错，让机主手填版本。
func versionFromFileName(pattern, name string) (string, error) {
	base := filepath.Base(name)
	ext := filepath.Ext(base)
	stem := duplicateFileSuffix.ReplaceAllString(strings.TrimSuffix(base, ext), "")
	matchName := stem + ext
	if strings.Contains(pattern, "{version}") {
		if re, err := assetVersionRegexp(pattern); err == nil {
			if m := re.FindStringSubmatch(matchName); len(m) == 2 && m[1] != "" {
				return m[1], nil
			}
		}
	}
	if m := looseVersionRe.FindStringSubmatch(matchName); len(m) == 2 && m[1] != "" {
		return m[1], nil
	}
	return "", fmt.Errorf("无法从文件名 %q 识别版本号，请手动填写版本", base)
}

func assetVersionRegexp(pattern string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString(`(?i)^`)
	rest := pattern
	for {
		i := strings.Index(rest, "{version}")
		if i < 0 {
			b.WriteString(wildcardRegexp(rest))
			break
		}
		b.WriteString(wildcardRegexp(rest[:i]))
		b.WriteString(`([0-9]+(?:\.[0-9A-Za-z]+)*(?:[-+][0-9A-Za-z.-]+)?)`)
		rest = rest[i+len("{version}"):]
	}
	b.WriteString(`$`)
	return regexp.Compile(b.String())
}

func wildcardRegexp(s string) string {
	parts := strings.Split(s, "*")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	return strings.Join(parts, `.*`)
}
