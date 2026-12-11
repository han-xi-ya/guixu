package main

import (
	"errors"

	"github.com/vivaui/viva/app"
	vivaui "github.com/vivaui/viva/ui"
	"guixu/internal/artifact"
	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/spec"
	"guixu/internal/ui"
)

// archivePages registers archive-only management pages (opaque release files, never
// launch targets) and routes them through the shared hosted-style archive panel.
func archivePages(m *ui.Model, inv *app.Invalidator) []softwarePage {
	var pages []softwarePage
	for _, s := range spec.ArchiveSources() {
		art := artifact.New()
		art.CacheFile = dataroot.ReleasesCacheFile() // 清单缓存跨重启复用（限流止血）
		store := engine.ArchiveStore{Root: dataroot.Root(), Source: s, Client: art}
		repo := s.Source.Owner + "/" + s.Source.Name
		var cache []engine.ArchiveRelease // 最近一次查询到的发布包，按版本找回带 asset 的条目
		m.SetArchivePanel(s.ID, ui.ArchiveActions{
			Name: s.NameCN, Summary: s.Description,
			Repo: repo,
			Load: func(done func(local []string, err error)) {
				go func() {
					vs, err := store.Local()
					inv.Post(func() { done(vs, err) })
				}()
			},
			Remote: func(done func(rows []ui.ArchiveRelease, cached bool, err error)) {
				go func() {
					rs, cached, err := store.Releases()
					cache = rs
					out := make([]ui.ArchiveRelease, 0, len(rs))
					for _, r := range rs {
						digest, size := r.Display()
						out = append(out, ui.ArchiveRelease{Version: r.Version, DigestText: digest, SizeText: size})
					}
					inv.Post(func() { done(out, cached, err) })
				}()
			},
			Archive: func(version string, transfer *ui.DownloadProgress, done func(err error)) {
				var target engine.ArchiveRelease
				for _, r := range cache {
					if r.Version == version {
						target = r
					}
				}
				if target.Version == "" {
					inv.Post(func() { done(errUnknownArchive) })
					return
				}
				store.OnDownload = func(done_, total int64) {
					if transfer.Report(done_, total) {
						inv.Invalidate()
					}
				}
				go func() {
					err := store.Save(target)
					inv.Post(func() { done(err) })
				}()
			},
			Verify: func(version string, done func(err error)) {
				go func() {
					err := store.Verify(version)
					inv.Post(func() { done(err) })
				}()
			},
			Remove: func(version string, done func(err error)) {
				go func() {
					err := store.Remove(version)
					inv.Post(func() { done(err) })
				}()
			},
		})
		pages = append(pages, softwarePage{id: s.ID, title: s.NameCN, category: s.Category, view: func(c vivaui.C) { m.Archive(c, s.ID) }})
	}
	return pages
}

// managementTabs is a management page's corner-tab wiring. nil means the page has
// no version content, and the shell then draws no segment at all.
type managementTabs struct {
	// Tab points at the caller's active-tab state; the empty string opens 控制台.
	Tab *string
	// Loader runs on every frame the 版本管理 tab is shown, so it must be
	// idempotent. nil = entering the tab loads nothing (the content is already read).
	Loader func()
	// Lock suspends tab switching while a confirmation is open.
	Lock func() bool
}

// managementPage draws a standalone management page (Windows packages, special
// backends) through ui.PageShell, the same header, corner tabs and card chrome
// the hosted console uses. The caller keeps its kernel: which tab is active, what
// remote data the versions tab fetches, and what the page may touch. body renders
// the cards of the active tab inside the single scroll region.
func managementPage(c vivaui.C, id, kind, title, summary string, tabs *managementTabs, body func(active string)) {
	shell := ui.PageShell{ID: id, Kind: kind, Title: title, Summary: summary}
	if tabs != nil && tabs.Tab != nil {
		shell.Tabs, shell.Tab, shell.Loader, shell.Lock = ui.ManagedTabs(), tabs.Tab, tabs.Loader, tabs.Lock
	}
	shell.View(c, body)
}

// managementSection is a titled card of a management page.
func managementSection(c vivaui.C, title string, body func()) {
	ui.SectionCard(c, title, body)
}

var errUnknownArchive = errors.New("请先查询可校验版本，再选择要归档的发布包")
