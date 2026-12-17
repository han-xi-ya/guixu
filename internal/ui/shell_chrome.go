package ui

import "github.com/vivaui/viva/ui"

// VersionsTab is the corner tab that carries remote version content on every
// managed page. The label is decided here once; hosted and standalone pages read
// it from the same constant.
const VersionsTab = "版本管理"

// consoleTab is the default corner tab: local state and lifecycle, no upstream.
const consoleTab = "控制台"

// ManagedTabs is the corner tab set of a page that has version content. A page
// without version content passes no tabs at all, and the shell then draws no
// segment (缺席按能力整件不画). The slice is read-only chrome: View never writes it.
func ManagedTabs() []string { return managedTabs }

var managedTabs = []string{consoleTab, VersionsTab}

// PageShell is the single chrome shared by the hosted console and every
// standalone management page: software logo, name, boundary summary, the corner
// tab segment, and one scroll region of section cards. Only the shell draws that
// header; kernel differences (which panels live on which tab, where remote data
// comes from, what the page may touch) stay with the caller.
type PageShell struct {
	// ID keys the header, the tab strip and the scroll region, so switching tabs
	// starts the body at the top again.
	ID string
	// Logo paints the software mark. nil falls back to the catalog list logo for
	// ID; an empty ID draws no logo slot. A fallback ID without artwork draws no
	// slot either (ListLogo 不占空位)，标题随之左移。
	Logo func(c ui.C)
	// Kind is the optional muted kicker above the title (empty = not drawn).
	Kind string
	// Title names the page, Summary states its boundary.
	Title   string
	Summary string
	// Tabs are the corner labels in reading order; the first is the default.
	// Fewer than two labels draw no segment.
	Tabs []string
	// Tab points at the caller's active-tab state. The empty string means Tabs[0],
	// so a page that never touched it still opens on the default tab.
	Tab *string
	// Lock suspends tab switching while, say, a destructive confirmation is open.
	Lock func() bool
	// Loader runs on every frame the versions tab is active, so it must be
	// idempotent (see Model.remoteVersions). nil = nothing to fetch.
	Loader func()
	// Toolbar draws optional controls below the header, outside the scroll region.
	Toolbar func(ui.C)
	// Scroll names the scroll region for accessibility; nil uses the title.
	Scroll func(tab string) string
}

// active reports the tab the shell draws.
func (s *PageShell) active() string {
	if s.Tab == nil || *s.Tab == "" {
		return s.defaultTab()
	}
	return *s.Tab
}

func (s *PageShell) defaultTab() string {
	if len(s.Tabs) == 0 {
		return ""
	}
	return s.Tabs[0]
}

// View draws the shared header, then hands the resolved tab to body, which
// renders that tab's cards inside the single scroll region.
func (s *PageShell) View(c ui.C, body func(tab string)) {
	s.header(c)
	if s.Toolbar != nil {
		s.Toolbar(c)
	}
	tab := s.active()
	if tab == VersionsTab && s.Loader != nil {
		s.Loader()
	}
	raw := ""
	if s.Tab != nil {
		raw = *s.Tab
	}
	label := s.Title
	if s.Scroll != nil {
		label = s.Scroll(tab)
	}
	ui.Scroll(c.Key(s.ID+":"+raw)).Fill().AlwaysScrollbars().ScrollbarLabels(label, "").Children(func() {
		ui.Column(c).FillWidth().Gap(space12).Children(func() { body(tab) })
	})
}

func (s *PageShell) header(c ui.C) {
	ui.Row(c.Key(s.ID + ":header")).FillWidth().Items(ui.Center).Gap(space12).Children(func() {
		switch {
		case s.Logo != nil:
			s.Logo(c)
		case s.ID != "":
			ListLogo(c, s.ID)
		}
		ui.Column(c).Basis(0).Grow(1).Gap(2).Children(func() {
			if s.Kind != "" {
				ui.Text(c, s.Kind).Muted()
			}
			ui.Text(c, s.Title).FillWidth().Ellipsis().FontSize(c.Theme().Metrics.ScaledText(font22)).Bold()
			if s.Summary != "" {
				ui.Wrap(c, s.Summary).FillWidth().Muted()
			}
		})
		if len(s.Tabs) < 2 {
			return
		}
		locked := s.Lock != nil && s.Lock()
		ui.Row(c.Key(s.ID + ":tabs")).Shrink(0).Pad(3).Gap(2).Radius(radius8).Background(c.Theme().Muted).Children(func() {
			for _, label := range s.Tabs {
				// The active tab stays clickable (it is the accepted hosted look);
				// a pending confirmation only blocks leaving a tab.
				if segment(c, label, label == s.active(), locked && label != s.active()) {
					if s.Tab == nil {
						continue
					}
					if label == s.defaultTab() {
						*s.Tab = ""
					} else {
						*s.Tab = label
					}
				}
			}
		})
	})
}

// SectionCard is the titled card every managed page groups its content in: same
// padding, border and shadow as the hosted console, plus its heading.
// SectionCardInline 是标题与内容**同排**的紧凑卡：只有一行内容的头部卡
// （如"运行状态"）用它，标题不再独占一行（机主要求整卡一行排完）。
func SectionCardInline(c ui.C, title string, body func()) {
	panelCard(c.Key(title)).Children(func() {
		ui.Row(c.Key(title + ":row")).FillWidth().Items(ui.Center).Gap(10).Children(func() {
			ui.Text(c, title).FontSize(c.Theme().Metrics.ScaledText(17)).Bold()
			body()
		})
	})
}

func SectionCard(c ui.C, title string, body func()) {
	panelCard(c.Key(title)).Children(func() {
		ui.Wrap(c, title).FontSize(c.Theme().Metrics.ScaledText(17)).Bold()
		body()
	})
}

// Card 是无标题的卡片壳（panelCard 单源的导出面）：整页内容自带头部时，
// 不再重复一枚小标题（如测速页的表盘卡）。
func Card(c ui.C) ui.Box { return panelCard(c) }
