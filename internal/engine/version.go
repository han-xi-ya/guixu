package engine

import (
	"fmt"
	"strconv"
	"strings"
)

// Version 是**解析后**的版本号。
//
// # 为什么值得单出一个类型
//
// 三处账本的写法互不相同（实测）：
//
//	旧实现的 state/<id>.json  写 activeVersion:"v0.14.0"（**带 v**）
//	旧实现的版本目录名        是 <id>_0.14.0（**不带 v**）
//	旧实现的 active.txt         写 1.1.1（不带）
//
// 比较前不归一，就会造出一堆**假冲突/假漂移** —— 判据错了，结论就错
// （红线 F2/F5 的同族）。所以版本这一位的第一件事是**归一**，第二件事才是比较。
type Version struct {
	// Raw 是原始写法（一个字节都没动）。
	Raw string
	// Normalized 是归一后的写法：去首尾空白 + 剥掉前导 v/V。
	Normalized string
	// Core 是数字主干，如 "0.14.0" → []int{0, 14, 0}。
	Core []int
	// Prerelease 是预发布标记（不含前导 "-"），如 "beta.16"；正式版为空串。
	Prerelease string
	// Build 是构建元数据（不含前导 "+"）。
	Build string
}

// BadVersionError 是"这串东西不是版本号"。
type BadVersionError struct {
	// Raw 是原始输入。
	Raw string
	// Reason 是为什么不算版本号。
	Reason string
}

// Error 实现 error。
func (e *BadVersionError) Error() string {
	return fmt.Sprintf("版本号 %q 认不出：%s", e.Raw, e.Reason)
}

// NormalizeVersion 归一版本号的写法。
//
// 规则只有两条：
//
//  1. 去首尾空白；
//  2. 前导 v/V **且其后紧跟数字**时，剥掉这一个字符。
//
// 第 2 条的"紧跟数字"是实测逼出来的：不剥，"v0.14.0" 与 "0.14.0" 就是两个版本；
// 剥得太随意，"v" 开头的普通词会被误伤。
//
// **语义与 internal/ledger 的 normalizeVersion 一致** —— 两边必须一致，
// 否则引擎判"同版本"、账本判"漂移"，机主会看到自相矛盾的结论。
// （注：ledger 那份的注释把这条写反了，写的是"后面不是数字才剥"，
//
//	实现是"后面是数字才剥"。以实现为准，本包跟实现。）
func NormalizeVersion(raw string) string {
	v := strings.TrimSpace(raw)
	if len(v) > 1 && (v[0] == 'v' || v[0] == 'V') && v[1] >= '0' && v[1] <= '9' {
		return v[1:]
	}
	return v
}

// ParseVersion 解析版本号。
//
// 形状：`<主干>[.<数字>...][-<预发布>][+<构建>]`，
// 归一（去空白、剥前导 v）**先于**解析。
//
// 主干**最后一段**还接受"数字直接缀字母版次"的实测写法（keyviz 的 2.0.0a3、
// 1.0.0b2、0.14.0rc1 这一类上游就是不带 `-` 分隔发的）：数字留在主干，
// 字母缀并入预发布标记 —— 于是 `2.0.0a3` 与 `2.0.0` 比得动（正式版更大），
// `2.0.0a2 < 2.0.0a3` 也按版次判，不再退回字典序。
// **Normalized 仍是归一后的原写法**（剥 v、去空白），与 internal/ledger 的
// normalizeVersion 一字不差：这里只是把版本号**读开**，不改它的写法。
func ParseVersion(raw string) (Version, error) {
	norm := NormalizeVersion(raw)
	if norm == "" {
		return Version{}, &BadVersionError{Raw: raw, Reason: "空串不是版本号"}
	}
	rest := norm
	var build string
	if i := strings.IndexByte(rest, '+'); i >= 0 {
		build = rest[i+1:]
		rest = rest[:i]
	}
	var pre string
	if i := strings.IndexByte(rest, '-'); i >= 0 {
		pre = rest[i+1:]
		rest = rest[:i]
	}
	if rest == "" {
		return Version{}, &BadVersionError{Raw: raw, Reason: "缺数字主干"}
	}
	parts := strings.Split(rest, ".")
	core := make([]int, 0, len(parts))
	for i, p := range parts {
		if p == "" {
			return Version{}, &BadVersionError{Raw: raw, Reason: "数字主干里有空段"}
		}
		n, err := strconv.Atoi(p)
		suffix := ""
		if err != nil {
			if i != len(parts)-1 {
				return Version{}, &BadVersionError{Raw: raw, Reason: fmt.Sprintf("主干段 %q 不是数字", p)}
			}
			if n, suffix, err = alphaSuffix(p); err != nil {
				return Version{}, &BadVersionError{Raw: raw, Reason: fmt.Sprintf("主干段 %q 不是数字", p)}
			}
			if pre != "" {
				suffix += "." + pre // "2.0.0a3-beta" → 预发布 a3.beta
			}
			pre = suffix
		}
		if n < 0 {
			return Version{}, &BadVersionError{Raw: raw, Reason: fmt.Sprintf("主干段 %q 是负数", p)}
		}
		core = append(core, n)
	}
	return Version{
		Raw:        raw,
		Normalized: norm,
		Core:       core,
		Prerelease: pre,
		Build:      build,
	}, nil
}

// alphaSuffix 拆"数字+字母版次"这一段：数字部分是主干段，字母缀是预发布标记。
// 只有 `<数字><字母开头且全为字母数字>` 这种形状才算（"x1"、"1_2"、"1.0.x" 一律不算，
// 认不出就报错比编一个版本好 —— 红线 F2 同族：判据错了结论就错）。
func alphaSuffix(seg string) (int, string, error) {
	i := 0
	for i < len(seg) && seg[i] >= '0' && seg[i] <= '9' {
		i++
	}
	if i == 0 || i == len(seg) || !isAlphaByte(seg[i]) {
		return 0, "", fmt.Errorf("段 %q 不是数字带字母版次的写法", seg)
	}
	for _, b := range []byte(seg[i:]) {
		if !isAlphaByte(b) && !(b >= '0' && b <= '9') {
			return 0, "", fmt.Errorf("段 %q 的字母缀里有非常规字符", seg)
		}
	}
	n, err := strconv.Atoi(seg[:i])
	if err != nil {
		return 0, "", err
	}
	return n, seg[i:], nil
}

func isAlphaByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// CompareVersions 比较两个版本号：a<b 返回 -1，a==b 返回 0，a>b 返回 1。
//
// 口径：
//
//   - 数字主干**按数值**逐段比（短的补 0）—— 所以 "0.9.3" < "0.14.0"，
//     字典序比会得出相反结论（红线 F2 同族：比法错了，结论就错）。
//   - 主干相同时比预发布标记：无标记的（正式版）**大于**有标记的。
//   - 预发布标记按标识逐个比：纯数字标识按数值比，数字标识小于字母标识，
//     字母标识按字典序比；前缀相同时标识多的大。
//   - 构建元数据（+ 之后）**不计入**比较。
//
// 任一版本号解析不了就返回错误 —— 不许拿"字符串不相等"当"版本不相等"混过去。
func CompareVersions(a, b string) (int, error) {
	va, err := ParseVersion(a)
	if err != nil {
		return 0, err
	}
	vb, err := ParseVersion(b)
	if err != nil {
		return 0, err
	}
	return compareParsed(va, vb), nil
}

// compareParsed 比较两个已解析的版本号。
func compareParsed(a, b Version) int {
	if c := compareCore(a.Core, b.Core); c != 0 {
		return c
	}
	return comparePrerelease(a.Prerelease, b.Prerelease)
}

// compareCore 逐段比数字主干。
func compareCore(a, b []int) int {
	n := len(a)
	if len(b) > n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		av, bv := 0, 0
		if i < len(a) {
			av = a[i]
		}
		if i < len(b) {
			bv = b[i]
		}
		if av != bv {
			if av < bv {
				return -1
			}
			return 1
		}
	}
	return 0
}

// comparePrerelease 比预发布标记。
func comparePrerelease(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return 1 // 正式版 > 预发布版
	}
	if b == "" {
		return -1
	}
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	n := len(as)
	if len(bs) > n {
		n = len(bs)
	}
	for i := 0; i < n; i++ {
		if i >= len(as) {
			return -1 // 标识少的一方小
		}
		if i >= len(bs) {
			return 1
		}
		if c := compareIdentifier(as[i], bs[i]); c != 0 {
			return c
		}
	}
	return 0
}

// compareIdentifier 比一个预发布标识。
func compareIdentifier(x, y string) int {
	xn, xerr := strconv.Atoi(x)
	yn, yerr := strconv.Atoi(y)
	switch {
	case xerr == nil && yerr == nil:
		if xn != yn {
			if xn < yn {
				return -1
			}
			return 1
		}
		return 0
	case xerr == nil:
		return -1 // 数字标识 < 字母标识
	case yerr == nil:
		return 1
	default:
		return strings.Compare(x, y)
	}
}

// VersionsEqual 判两个版本号**是不是同一个写法**（归一后逐字符相同）。
//
// **与 internal/ledger 的 versionsEqual 同语义** —— 那边用它判"账记的版本与
// 盘上的目录是不是同一个"，这边必须给出一样的答案，否则两边会互相打脸。
//
// 注意与 CompareVersions 的分工：
//
//	VersionsEqual("1.0", "1.0.0")     = false（写法不同）
//	CompareVersions("1.0", "1.0.0")   = 0    （版本相同）
//
// 判"是不是同一个版本目录/同一个版本号"用前者；判"谁更新"用后者。
func VersionsEqual(a, b string) bool {
	return NormalizeVersion(a) == NormalizeVersion(b)
}
