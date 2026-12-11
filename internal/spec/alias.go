package spec

import "strings"

// 别名表：把**外部现场的各种叫法**归一到归墟的 ID。
//
// 这不是可有可无的润色 —— 这是实测出来的事实：
//
//	模块 ID 是 `frpc`，但**安装目录前缀**是 `frp`（目录 `frp_0.71.0`、`frp_0.72.0`）
//
// ⇒ **目录前缀 ≠ 模块 ID ≠ 版本号**，三者各有各的约定。
// 不做归一，同一家软件在账里就是两条（实测：`frp` 与 `frpc` 被算成两家）。
//
// **本包只放数据与纯查询**（判据：spec 包里的函数不许含控制流 ——
// 见 spec_test.go 的 TestSpecPackageHasNoLogic）。
// 归一的**算法**在 internal/ledger（那里本来就要读两套账）。
// 这条分界与「差异只许出现在 internal/spec」一致：
// **差异的"是什么"归 spec，差异的"怎么处理"归读它的那一层**。
//
// 为此这里用 **map 索引**而不是"遍历别名表找匹配"：前者是纯查表（无控制流），
// 后者是决策（该归到 ledger）。

// Alias 是一条别名规则。
type Alias struct {
	// ID 是归墟自己的 ID（唯一键）。
	ID string
	// From 是旧产品里的叫法（目录前缀或模块 ID）。
	From []string
}

// aliases 是别名表。
//
// **目前只有一条**，因为实测只有一处不一致（旧实现的 frpc/frp）。
// 以后发现新的不对等，往这里加，并补判据。
var aliases = []Alias{
	{
		ID: "frpc",
		// 旧家的安装目录前缀与版本目录名都是 frp_*。
		From: []string{"frp"},
	},
}

// aliasIndex 是"旧叫法 → 归墟 ID"的查表索引。
var aliasIndex = buildIndex()

// buildIndex 建索引。**这是 init 期的一次性构造**，不是运行期决策。
func buildIndex() map[string]string {
	m := map[string]string{}
	for _, a := range aliases {
		for _, from := range a.From {
			m[strings.ToLower(from)] = a.ID
		}
	}
	return m
}

// prefixIndex 是"归墟 ID → 它在旧产品里的全部前缀形式"的查表索引。
var prefixIndex = buildPrefixIndex()

// buildPrefixIndex 建前缀索引。
func buildPrefixIndex() map[string][]string {
	m := map[string][]string{}
	for _, a := range aliases {
		m[strings.ToLower(a.ID)] = append(m[strings.ToLower(a.ID)], a.From...)
	}
	return m
}

// AllAliases 返回全部别名规则（纯查询）。
func AllAliases() []Alias {
	out := make([]Alias, len(aliases))
	copy(out, aliases)
	return out
}

// AliasOf 返回某个旧叫法对应的归墟 ID；没有对应则返回空串（纯查表）。
func AliasOf(name string) string {
	return aliasIndex[strings.ToLower(strings.TrimSpace(name))]
}

// AliasPrefixesOf 返回某个 ID 在旧产品里被叫过的所有前缀形式（纯查表）。
//
// 实测需要这个的原因：旧实现的目录 ID 是 `frpc`，但它下面的版本目录名是
// `frp_0.72.0` —— 前缀用的是别名而不是主 ID ⇒ 剥前缀时两个都要试。
func AliasPrefixesOf(id string) []string {
	return prefixIndex[strings.ToLower(strings.TrimSpace(id))]
}
