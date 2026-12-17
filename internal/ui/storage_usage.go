package ui

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"guixu/internal/dataroot"
)

type storageUsage struct {
	name         string
	bytes, files int64
	partial      bool
}
type softwareUsage struct {
	storageUsage
	versions []string
}
type storageReport struct {
	rows     []storageUsage
	data     []storageUsage
	software []*softwareUsage
	at       time.Time
	err      error
}

// Count ordinary files only. WalkDir never follows symbolic links; timed-out
// and unreadable trees retain the measured lower bound rather than becoming zero.
func measureStorage(ctx context.Context, root string) (r storageReport) {
	dirs, err := os.ReadDir(root)
	if err != nil {
		r.err = err
		return
	}
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		row := storageUsage{name: dir.Name()}
		base := filepath.Join(root, row.name)
		versions := base == dataroot.VersionsDirIn(root)
		data := strings.EqualFold(row.name, dataroot.DataDirName)
		var app *softwareUsage
		var child *storageUsage
		_ = filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if ctx.Err() != nil {
				row.partial = true
				if child != nil {
					child.partial = true
				}
				return fs.SkipAll
			}
			parent := filepath.Dir(path)
			if (versions || data) && parent == base {
				app, child = nil, nil
				if d != nil && d.IsDir() {
					u := storageUsage{name: d.Name()}
					if versions {
						app = &softwareUsage{storageUsage: u}
						r.software = append(r.software, app)
						child = &app.storageUsage
					} else {
						r.data = append(r.data, u)
						child = &r.data[len(r.data)-1]
					}
				}
			}
			if walkErr != nil {
				row.partial = true
				if child != nil {
					child.partial = true
				}
				return nil
			}
			if d.IsDir() {
				if app != nil && filepath.Dir(parent) == base && !dataroot.IsResidue(d.Name()) {
					app.versions = append(app.versions, d.Name())
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				row.partial = true
				if child != nil {
					child.partial = true
				}
				return nil
			}
			row.bytes += info.Size()
			row.files++
			if child != nil {
				child.bytes += info.Size()
				child.files++
			}
			return nil
		})
		r.rows = append(r.rows, row)
	}
	sort.SliceStable(r.rows, func(i, j int) bool { return r.rows[i].bytes > r.rows[j].bytes })
	sort.SliceStable(r.software, func(i, j int) bool { return r.software[i].bytes > r.software[j].bytes })
	r.at = time.Now()
	return
}
