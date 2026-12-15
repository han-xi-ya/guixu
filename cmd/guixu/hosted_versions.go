package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/vivaui/viva/app"
	vui "github.com/vivaui/viva/ui"

	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/procexec"
	"guixu/internal/spec"
	"guixu/internal/ui"
)

// Numeric releases first, newest to oldest. Preserve a deterministic order
// for equivalent spellings and for legacy labels without a numeric version.
func compareLocalRows(a, b ui.LocalVersionRow) int {
	if n, err := engine.CompareVersions(a.Version, b.Version); err == nil {
		if n != 0 {
			return -n
		}
	} else {
		_, ea := engine.ParseVersion(a.Version)
		_, eb := engine.ParseVersion(b.Version)
		if ea == nil {
			return -1
		}
		if eb == nil {
			return 1
		}
	}
	return strings.Compare(a.Version, b.Version)
}

func wireHostedVersions(m *ui.Model, inv *app.Invalidator) {
	root := dataroot.Root()
	panel := ui.HostedVersionPanel{
		Load: func(id string) ([]ui.LocalVersionRow, error) {
			book, err := ledger.ReadOwnLedger(root)
			if err != nil {
				return nil, err
			}
			e := book.Entries[id]
			if e == nil {
				return nil, nil
			}
			rows := make([]ui.LocalVersionRow, 0, len(e.Versions))
			for _, version := range e.Versions {
				dir, err := engine.LocalVersionDir(root, book, id, version)
				row := ui.LocalVersionRow{Version: version, Directory: dir, Selected: version == e.ActiveVersion}
				if err != nil {
					row.Problem = err.Error()
				}
				rows = append(rows, row)
			}
			slices.SortFunc(rows, compareLocalRows)
			return rows, nil
		},
		Select: func(id, version string, done func(error, string)) {
			go func() {
				err := engine.SelectLocalVersion(root, id, version)
				var note string
				if err == nil {
					refreshHostedLink(id)       // 桌面链跟到新版真身
					note = repointHostedMCP(id) // 客户端 MCP 登记同步跟
				}
				inv.Post(func() { done(err, note) })
			}()
		},
		OpenDirectory: func(id, version string) error {
			book, err := ledger.ReadOwnLedger(root)
			if err != nil {
				return err
			}
			dir, err := engine.LocalVersionDir(root, book, id, version)
			if err != nil {
				return err
			}
			return procexec.OpenDirectory(dir)
		},
		OpenRepository: func(id string) error {
			s, ok := spec.Get(id)
			if ok && s.Source.Kind == "Site" {
				return app.OpenURL(s.Source.FeedURL)
			}
			if !ok || s.Source.Kind != "Github" || s.Source.Owner == "" || s.Source.Name == "" {
				return fmt.Errorf("%s 没有登记官方仓库", id)
			}
			return procexec.OpenRelease(s.Source.RepositoryURL())
		},
	}
	m.SetVersionsPanel(func(c vui.C, id string) { panel.View(c, id, m) })
}
