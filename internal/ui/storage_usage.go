package ui

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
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
		var app *softwareUsage
		_ = filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if ctx.Err() != nil {
				row.partial = true
				if app != nil {
					app.partial = true
				}
				return fs.SkipAll
			}
			parent := filepath.Dir(path)
			if versions && parent == base {
				app = nil
				if d != nil && d.IsDir() {
					app = &softwareUsage{storageUsage: storageUsage{name: d.Name()}}
					r.software = append(r.software, app)
				}
			}
			if walkErr != nil {
				row.partial = true
				if app != nil {
					app.partial = true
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
				if app != nil {
					app.partial = true
				}
				return nil
			}
			row.bytes += info.Size()
			row.files++
			if app != nil {
				app.bytes += info.Size()
				app.files++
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
