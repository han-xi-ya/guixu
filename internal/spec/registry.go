package spec

import (
	"fmt"
	"sort"
	"strings"
)

// registry 是**目录元数据的单源**：首页列表、搜索、导航三处共用一份。
//
// 一条从旧家抄来的纪律：**描述裁剪口径只有一个成文处**，UI 与泵不再截第二次。

type specRegistry map[string]Spec

var registry = specRegistry{}

// Validate 检查声明是否具备其来源及包形态所需的字段，不判断引擎是否已实现该形态。
func Validate(s Spec) error {
	require := func(field, value string) error {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("spec %q 缺少 %s", s.ID, field)
		}
		return nil
	}
	for _, f := range [...]struct{ key, value string }{
		{"id", s.ID}, {"nameCn", s.NameCN}, {"source.kind", s.Source.Kind}, {"asset.kind", s.Asset.Kind},
	} {
		if err := require(f.key, f.value); err != nil {
			return err
		}
	}
	switch s.Source.Kind {
	case "Github":
		if err := require("source.owner", s.Source.Owner); err != nil {
			return err
		}
		if err := require("source.name", s.Source.Name); err != nil {
			return err
		}
	case "Site", "Direct":
		if err := require("source.feedUrl", s.Source.FeedURL); err != nil {
			return err
		}
	}
	switch strings.ToLower(s.Asset.Kind) {
	case "zip", "bareexe":
		if err := require("asset.pattern", s.Asset.Pattern); err != nil {
			return err
		}
		if err := require("layout.anchor", s.Layout.Anchor); err != nil {
			return err
		}
		if err := require("process.exe", s.Process.Exe); err != nil {
			return err
		}
	}
	if s.MCP != nil {
		if err := require("mcp.exe", s.MCP.Exe); err != nil {
			return err
		}
		if err := require("mcp.name", s.MCP.Name); err != nil {
			return err
		}
		if s.MCP.HostScoped && (s.Quirks.SharedProfile == "" || s.MCP.Exe != s.Process.Exe || s.MCP.UnsetProfileEnv == "") {
			return fmt.Errorf("spec %q 的单主机 MCP 必须使用同一程序及便携资料", s.ID)
		}
	}
	return nil
}

func (r specRegistry) register(s Spec) error {
	if _, exists := r[s.ID]; exists {
		return fmt.Errorf("spec ID %q 重复登记", s.ID)
	}
	if err := Validate(s); err != nil {
		return err
	}
	r[s.ID] = s
	return nil
}

// Register 供初始化时登记声明；失败不会改变目录。
func Register(s Spec) error { return registry.register(s) }

// mustRegister 让内置声明错误在初始化时直接暴露。
func mustRegister(s Spec) {
	if err := Register(s); err != nil {
		panic(err)
	}
}

// All 返回全部已登记的 Spec，按 ID 排序。
func All() []Spec {
	out := make([]Spec, 0, len(registry))
	for _, s := range registry {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Get 按 id 取一份 Spec 的六面数据（纯查表，无控制流）。
// 第二个返回值 false 表示"这家还没登记"，上层据此明说，不许折成空数据。
func Get(id string) (Spec, bool) {
	s, ok := registry[id]
	return s, ok
}

// CatalogFor 返回某 id 的目录条目。
func CatalogFor(id string) []CatalogEntry {
	s, ok := registry[id]
	if !ok {
		return nil
	}
	return []CatalogEntry{entryFor(s)}
}

func entryFor(s Spec) CatalogEntry {
	return CatalogEntry{
		ID: s.ID, NameCN: s.NameCN, Category: s.Category,
		Aliases: s.Aliases, Hidden: s.Hidden, Description: s.Description,
	}
}

// Catalog 返回全部目录条目，按 ID 排序。
func Catalog() []CatalogEntry {
	out := make([]CatalogEntry, 0, len(registry))
	for _, s := range registry {
		out = append(out, entryFor(s))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
