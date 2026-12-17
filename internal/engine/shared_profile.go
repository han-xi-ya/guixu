package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/pathinfo"
	"guixu/internal/platform/windows/procinfo"
	"guixu/internal/spec"
)

type profileKind uint8

const (
	profileMissing profileKind = iota
	profileMarker
	profileLocal
	profileLinked
)

// A package README alone is the upstream portable marker, not user data.
func inspectSharedProfile(path, shared string) (profileKind, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return profileMissing, nil
	}
	if err != nil {
		return 0, err
	}
	if !pathinfo.Plain(fi) {
		target, err := os.Readlink(path)
		if err != nil || !strings.EqualFold(filepath.Clean(target), filepath.Clean(shared)) {
			return 0, fmt.Errorf("便携资料路径存在非托管联接：%s", path)
		}
		if err := plainDirs(shared); err != nil {
			return 0, err
		}
		return profileLinked, nil
	}
	if !fi.IsDir() {
		return 0, fmt.Errorf("便携资料路径不是目录：%s", path)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return 0, err
	}
	for _, entry := range entries {
		if !strings.EqualFold(entry.Name(), "README.txt") {
			return profileLocal, nil
		}
		info, err := entry.Info()
		if err != nil {
			return 0, err
		}
		if !info.Mode().IsRegular() || !pathinfo.Plain(info) {
			return 0, fmt.Errorf("便携资料中有非常规文件：%s", filepath.Join(path, entry.Name()))
		}
	}
	return profileMarker, nil
}

func checkUnrecordedProfile(dir string, s spec.Spec, book *ledger.OwnLedger) error {
	if err := plainDirs(dir); err != nil {
		return err
	}
	rel, err := AnchorPath(dir, s)
	if err != nil {
		// An interrupted install publishes the anchor before its receipt. An
		// unrecognized directory may be somebody's manually saved backup.
		return fmt.Errorf("未登记的落位可能含便携资料，请先核对：%s：%w", dir, err)
	}
	path := filepath.Join(dir, filepath.Dir(rel), s.Quirks.SharedProfile)
	shared, err := filepath.Abs(dataroot.FeatureDataDirIn(book.Root, s.ID))
	if err != nil {
		return err
	}
	kind, err := inspectSharedProfile(path, shared)
	if err != nil {
		return err
	}
	if kind == profileLocal {
		return fmt.Errorf("未登记的落位含便携资料，未覆盖：%s", path)
	}
	return nil
}

// PrepareActiveProfile prepares the portable profile of the still-active exe.
// Callers resolving a shortcut or a MCP entry pass their exact executable so
// a concurrent version switch cannot silently rebind the action.
func PrepareActiveProfile(root, id, exe string) error {
	s, err := specOf(id)
	if err != nil || s.Quirks.SharedProfile == "" {
		return err
	}
	return ledger.WithOwnWrite(root, func(book *ledger.OwnLedger) error {
		dir, err := LocalVersionDir(root, book, id, activeOf(book, id))
		if err != nil {
			return err
		}
		if !strings.EqualFold(filepath.Clean(exe), filepath.Join(dir, s.Process.Exe)) {
			return errors.New("生效版本已变化，请重新检测")
		}
		return prepareSharedProfile(root, book, s, dir)
	})
}

// prepareSharedProfile runs under the ledger lock. All conflicts are checked
// before moving anything. MoveNew preserves the original directory (including
// the portable vault key and SQLite sidecars) without copying or overwriting it.
func prepareSharedProfile(root string, book *ledger.OwnLedger, s spec.Spec, dir string) error {
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	shared := dataroot.FeatureDataDirIn(root, s.ID)
	kind, err := inspectSharedProfile(shared, "")
	if err != nil {
		return err
	}
	if kind != profileMissing {
		if err := plainDirs(shared); err != nil {
			return err
		}
	}
	target := filepath.Join(dir, s.Quirks.SharedProfile)
	paths := []string{target}
	if entry := book.Entries[s.ID]; entry != nil {
		for _, version := range entry.Versions {
			installed, err := LocalVersionDir(root, book, s.ID, version)
			if err != nil {
				return err
			}
			path := filepath.Join(installed, s.Quirks.SharedProfile)
			if !strings.EqualFold(path, target) {
				paths = append(paths, path)
			}
		}
	}
	var source string
	var links []string
	for _, path := range paths {
		if err := plainDirs(filepath.Dir(path)); err != nil {
			return err
		}
		layout, err := inspectSharedProfile(path, shared)
		if err != nil {
			return err
		}
		switch layout {
		case profileLinked:
			continue
		case profileLocal:
			if source != "" || kind == profileLocal {
				other := source
				if other == "" {
					other = shared
				}
				return fmt.Errorf("发现两份独立便携资料，未合并或覆盖：%s 和 %s", other, path)
			}
			source = path
		}
		links = append(links, path)
	}
	if len(links) == 0 {
		return nil
	}
	if err := checkProfileIdle(root, s, links); err != nil {
		return err
	}
	if err := plainDirs(root); err != nil {
		return err
	}
	parent := filepath.Dir(shared)
	if err := os.Mkdir(parent, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := plainDirs(parent); err != nil {
		return err
	}
	if source != "" {
		if err := clearProfileMarker(shared); err != nil {
			return err
		}
		if err := pathinfo.MoveNew(source, shared); err != nil {
			return fmt.Errorf("迁移便携资料失败，原目录仍在 %s：%w", source, err)
		}
		// Repair the original exe first so old desktop shortcuts still work.
		if err := pathinfo.Junction(source, shared); err != nil {
			return errors.Join(fmt.Errorf("联接便携资料失败，资料位于 %s：%w", shared, err), pathinfo.MoveNew(shared, source))
		}
	} else if kind == profileMissing {
		if err := os.Mkdir(shared, 0o700); err != nil {
			return err
		}
	}
	for _, path := range links {
		if path == source {
			continue
		}
		if err := clearProfileMarker(path); err != nil {
			return err
		}
		if err := pathinfo.Junction(path, shared); err != nil {
			return fmt.Errorf("建立便携资料联接 %s：%w", path, err)
		}
	}
	return nil
}

func clearProfileMarker(path string) error {
	kind, err := inspectSharedProfile(path, "")
	if err != nil || kind == profileMissing {
		return err
	}
	if kind != profileMarker {
		return fmt.Errorf("便携资料目录不是空包标记，未覆盖：%s", path)
	}
	if err := os.Remove(filepath.Join(path, "README.txt")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return pathinfo.RemoveDir(path)
}

func checkProfileIdle(root string, s spec.Spec, links []string) error {
	ps, err := procinfo.FindByName(s.Process.Exe)
	if err != nil {
		return err
	}
	prefix := strings.ToLower(dataroot.SoftwareDirIn(root, s.ID) + string(os.PathSeparator))
	for _, p := range ps {
		if p.DetailErr != nil || p.Path == "" {
			return fmt.Errorf("无法核实 %s 进程，请退出窗口及 MCP 后台再试", s.NameCN)
		}
		if !strings.HasPrefix(strings.ToLower(filepath.Clean(p.Path)), prefix) {
			continue
		}
		for _, link := range links {
			if strings.EqualFold(filepath.Dir(p.Path), filepath.Dir(link)) {
				return fmt.Errorf("%s 仍在使用版本内的资料，请退出窗口及 MCP 后台再试", s.NameCN)
			}
		}
	}
	return nil
}
