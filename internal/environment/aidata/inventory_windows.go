// Package aidata inventories known AI CLI data locations using filesystem metadata only.
package aidata

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"guixu/internal/environment/detect"
	"guixu/internal/platform/windows/pathinfo"
)

// Report contains existing allowlisted locations. Directory rows may overlap.
type Report struct {
	Rows []Row
}

// Row describes logical bytes and regular-file count, without opening any data file.
// Coverage explains what was excluded from the totals, if anything.
type Row struct {
	Label, Path      string
	Bytes, Files     int64
	Coverage         ScanCoverage
	IsDir            bool
	CleanupCandidate bool // Known cache or log; not a deletion authorization.
}

// ScanCoverage records why a directory's totals exclude some entries.
type ScanCoverage uint8

const (
	ScanSkippedSpecial ScanCoverage = 1 << iota // Links and special entries are outside the scan scope.
	ScanLimited                                 // Entry count or nesting depth limit reached.
	ScanInterrupted                             // Context cancelled or expired.
	ScanUnreadable                              // A directory could not be opened or enumerated.
)

// Supported reports whether the tool has an inventory layout.
func Supported(id string) bool {
	return id == "claude" || id == "codex" || id == detect.ToolOmp
}

// Inspect discovers existing locations and measures each directory at most once.
// It returns discovered rows and any completed counts even on cancellation.
func Inspect(ctx context.Context, id string) (Report, error) {
	if !Supported(id) {
		return Report{}, fs.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Report{}, err
	}
	s := inventory{ctx: ctx, roots: make(map[string]string), indices: make(map[string]int)}
	s.discover(id, home)
	s.measure()
	if err := ctx.Err(); err != nil {
		return Report{s.rows}, err
	}
	return Report{s.rows}, s.err
}

type inventory struct {
	ctx     context.Context
	rows    []Row
	roots   map[string]string
	indices map[string]int
	err     error
	visited int
}

func pathKey(path string) string { return strings.ToUpper(path) }

func samePath(a, b string) bool { return strings.EqualFold(a, b) }

func (s *inventory) noteError(err error) {
	// Unavailable optional locations do not prevent unrelated rows from
	// appearing. Do not return raw paths for failures inside a data directory.
	if errors.Is(err, fs.ErrPermission) {
		s.err = fs.ErrPermission
	} else if s.err == nil && !errors.Is(err, fs.ErrNotExist) {
		s.err = errors.New("could not inspect an AI CLI data location")
	}
}

// Resolve redirects only for separately requested roots (including the user
// home), not subdirectories encountered inside one. The displayed resolved
// path is also suitable for the ordinary-directory Explorer action.
func (s *inventory) resolveRoot(path string) (resolved string) {
	if !filepath.IsAbs(path) || s.ctx.Err() != nil {
		return ""
	}
	key := pathKey(path)
	if cached, ok := s.roots[key]; ok {
		return cached
	}
	defer func() { s.roots[key] = resolved }()
	var err error
	resolved, err = resolveDirectory(s.ctx, path, 0)
	if err != nil {
		s.noteError(err)
		return ""
	}
	return resolved
}

func resolveDirectory(ctx context.Context, path string, depth int) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if depth == maxDepth {
		return "", fs.ErrInvalid
	}
	if parent := filepath.Dir(path); parent != path {
		plainParent, err := resolveDirectory(ctx, parent, depth+1)
		if err != nil {
			return "", err
		}
		path = filepath.Join(plainParent, filepath.Base(path))
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if pathinfo.Plain(info) {
		if !info.IsDir() {
			return "", fs.ErrInvalid
		}
		return path, nil
	}
	// Go no longer gives Windows junctions ModeSymlink, so EvalSymlinks
	// does not resolve them. Readlink supports both name-redirection types
	// and rejects other reparse points.
	target, err := os.Readlink(path)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return resolveDirectory(ctx, filepath.Clean(target), depth+1)
}

func (s *inventory) addGroup(root, label string, locations []location) {
	if root == "" {
		return
	}
	s.add(root, location{name: ".", label: label, isDir: true})
	for _, loc := range locations {
		loc.label = label + " · " + loc.label
		s.add(root, loc)
	}
}

func (s *inventory) add(root string, loc location) string {
	if s.ctx.Err() != nil {
		return ""
	}
	path := filepath.Join(root, loc.name)
	key := pathKey(path)
	if i, ok := s.indices[key]; ok {
		if s.rows[i].IsDir == loc.isDir {
			// An explicit data root can overlap a known cache path. Keep the more conservative role.
			s.rows[i].CleanupCandidate = s.rows[i].CleanupCandidate && loc.cleanup
			return s.rows[i].Path
		}
		return ""
	}
	// Check every allowlisted component before probing descendants. In
	// particular, profiles/<name> must not bypass a redirected profiles dir.
	var info fs.FileInfo
	for name := range strings.SplitSeq(loc.name, string(filepath.Separator)) {
		if s.ctx.Err() != nil {
			return ""
		}
		root = filepath.Join(root, name)
		var err error
		info, err = os.Lstat(root)
		if err != nil {
			s.noteError(err)
			return ""
		}
		if !pathinfo.Plain(info) || (root != path && !info.IsDir()) {
			return ""
		}
	}
	row := Row{Label: loc.label, Path: path, IsDir: loc.isDir, CleanupCandidate: loc.cleanup}
	if loc.isDir {
		if !info.IsDir() {
			return ""
		}
	} else {
		if !info.Mode().IsRegular() {
			return ""
		}
		row.Bytes, row.Files = info.Size(), 1
	}
	s.indices[key] = len(s.rows)
	s.rows = append(s.rows, row)
	return path
}

func (s *inventory) measure() {
	var dirs []int
	for i := range s.rows {
		if s.rows[i].IsDir {
			dirs = append(dirs, i)
		}
	}
	// Measure named children first, then reuse their totals from parents.
	// Longer paths sort before every possible ancestor; equal lengths retain
	// display order. This protects known groups from unrelated root contents.
	slices.SortStableFunc(dirs, func(a, b int) int { return len(s.rows[b].Path) - len(s.rows[a].Path) })
	for _, i := range dirs {
		row := &s.rows[i]
		row.Bytes, row.Files, row.Coverage = s.scanDir(row.Path, 0)
	}
}

const (
	readBatch  = 128
	maxEntries = 262144
	maxDepth   = 128
)

func (s *inventory) scanDir(path string, depth int) (bytes, files int64, coverage ScanCoverage) {
	if s.ctx.Err() != nil {
		return 0, 0, ScanInterrupted
	}
	if depth == maxDepth {
		return 0, 0, ScanLimited
	}
	// Recheck immediately before opening a directory, even when its type was
	// already supplied by the parent's enumeration.
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || !pathinfo.Plain(info) {
		return 0, 0, ScanUnreadable
	}
	dir, err := os.Open(path)
	if err != nil {
		return 0, 0, ScanUnreadable
	}
	defer dir.Close()
	// At the exact entry limit, still read to distinguish EOF from an entry
	// we would have to skip.
	for s.ctx.Err() == nil {
		// On Windows Readdir returns attributes and file sizes from directory
		// enumeration, so regular files need neither a Stat nor an open.
		entries, err := dir.Readdir(readBatch)
		for _, entry := range entries {
			if s.ctx.Err() != nil {
				return bytes, files, coverage | ScanInterrupted
			}
			if s.visited >= maxEntries {
				return bytes, files, coverage | ScanLimited
			}
			s.visited++
			switch {
			case !pathinfo.Plain(entry):
				coverage |= ScanSkippedSpecial
			case entry.IsDir():
				child := filepath.Join(path, entry.Name())
				var childBytes, childFiles int64
				var childCoverage ScanCoverage
				if i, ok := s.indices[pathKey(child)]; ok && s.rows[i].IsDir {
					row := s.rows[i] // already measured, including any exclusions
					childBytes, childFiles, childCoverage = row.Bytes, row.Files, row.Coverage
				} else {
					childBytes, childFiles, childCoverage = s.scanDir(child, depth+1)
				}
				bytes += childBytes
				files += childFiles
				coverage |= childCoverage
			case entry.Mode().IsRegular():
				bytes += entry.Size()
				files++
			default:
				coverage |= ScanSkippedSpecial
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				coverage |= ScanUnreadable
			}
			return bytes, files, coverage
		}
	}
	return bytes, files, coverage | ScanInterrupted
}
