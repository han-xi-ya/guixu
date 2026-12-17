package ui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"guixu/internal/spec"
)

func (m *Model) moduleGroups() []NavGroup {
	seen := make(map[string]bool)
	byCategory := make(map[string][]NavItem)
	add := func(item NavItem) {
		if seen[item.ID] {
			return
		}
		seen[item.ID] = true
		name := categoryTitle(strings.TrimSpace(item.Category))
		if name == "" {
			name = navUncategorized
		}
		byCategory[name] = append(byCategory[name], item)
	}
	for _, s := range spec.All() {
		if s.Hidden {
			// 不上目录；同 id 的自研功能页（装配层注入）照常上，否则专属页在目录里消失。
			continue
		}
		add(NavItem{ID: s.ID, Label: s.NameCN, Category: s.Category})
	}
	for _, item := range m.externalPages {
		add(item)
	}
	groups := make([]NavGroup, 0, len(byCategory))
	for name, items := range byCategory {
		sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
		groups = append(groups, NavGroup{Name: name, Items: items})
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })
	return groups
}

// moduleTotal 是模块目录里的条目总数：与 moduleGroups 同源（非隐藏 spec + 自研页，
// 按 ID 去重），供"模块目录"页签缀数用。
func (m *Model) moduleTotal() int {
	seen := make(map[string]bool, len(spec.All())+len(m.externalPages))
	for _, s := range spec.All() {
		if !s.Hidden {
			seen[s.ID] = true
		}
	}
	for _, item := range m.externalPages {
		seen[item.ID] = true
	}
	return len(seen)
}

func (m *Model) moduleCatalog(c ui.C, open func(string)) {
	tk := tokensFor(*c.Theme())
	ui.Scroll(c.Key("module-catalog")).Fill().AlwaysScrollbars().ScrollbarLabels("滚动模块目录", "").Children(func() {
		ui.Column(c).FillWidth().Gap(space8).Children(func() {
			for _, group := range m.moduleGroups() {
				ui.Text(c, fmt.Sprintf("%s (%d)", group.Name, len(group.Items))).Bold()
				ui.Flow(c.Key(group.Name)).FillWidth().Gap(space8).Children(func() {
					for _, item := range group.Items {
						key := c.Key("module:" + item.ID)
						card := ui.Row(key).Width(180).Pad(space8).Gap(space8).Items(ui.Center).
							Radius(radius8).Background(c.Theme().Card).Border(1, c.Theme().Border)
						card = navInteraction(card, tk, false)
						card.HitWith(ui.ID(key), "打开"+item.Label, gfx.HitOptions{Role: gfx.RoleButton})
						if s, ok := spec.Get(item.ID); ok && s.Description != "" {
							card.Tooltip(s.Description)
						} else if intro := toolIntroduction(item.ID); intro != "" {
							// 自研功能页不在 spec 名录，用内置说明补悬浮简介；无障碍名仍走 HitWith。
							card.Tooltip(intro)
						}
						card.Children(func() {
							ListLogo(key, item.ID)
							ui.Text(key, item.Label).Grow(1).Ellipsis()
						})
						if card.Clicked() {
							open(item.ID)
						}
					}
				})
			}
		})
	})
}
