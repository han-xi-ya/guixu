package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/pathinfo"
	"guixu/internal/platform/windows/procinfo"
	"guixu/internal/spec"
)

type Uninstaller interface {
	// Empty confirmation previews without taking a write lock.
	Uninstall(id, version, confirmation string) (RemovalPlan, error)
}

type RemovalPlan struct {
	Name, ID, Version, Path string
	Last, Active            bool
	SoleRemaining           string
}

func (p RemovalPlan) String() string {
	msg := fmt.Sprintf("%s (%s) %s：只删除托管版本目录 %s，不清理外部共享数据。", p.Name, p.ID, p.Version, p.Path)
	if p.SoleRemaining != "" {
		msg += " 下次启动将使用唯一剩余版本 " + p.SoleRemaining + "。"
	} else if p.Active && !p.Last {
		msg += " 将清除下次启动版本，请从剩余版本中选择。"
	}
	if p.Last {
		msg += " 卸载后回到未安装。"
	}
	return msg
}

type removal struct {
	root string
	find func(string) ([]*procinfo.Process, error)
}

func UninstallSlot(root string) Uninstaller { return removal{root, procinfo.FindByName} }

func safeVersion(v string) bool {
	return filepath.IsLocal(v) && v != "." && !strings.ContainsAny(v, `/\:*?"<>|~`) &&
		strings.TrimRight(v, ". ") == v && !dataroot.IsResidue(strings.ToLower(v))
}

func plainDirs(path string) error {
	if parent := filepath.Dir(path); parent != path {
		if err := plainDirs(parent); err != nil {
			return err
		}
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() || !pathinfo.Plain(fi) {
		return fmt.Errorf("目录 %s 不是普通目录（链接或重解析点），拒绝卸载", path)
	}
	return nil
}

func (r removal) Uninstall(id, version, confirmation string) (RemovalPlan, error) {
	s, ok := spec.Get(id)
	p := RemovalPlan{Name: s.NameCN, ID: id, Version: version}
	if !ok || !safeVersion(version) || r.root == "" {
		return p, fmt.Errorf("无效的软件、版本或数据根：%q %q %q", id, version, r.root)
	}
	if err := uninstallSpecOK(s); err != nil {
		return p, err
	}
	if confirmation != "" && confirmation != id+"@"+version {
		return p, fmt.Errorf("确认目标不符：需要 %s@%s", id, version)
	}
	root, err := filepath.Abs(r.root)
	if err != nil {
		return p, err
	}
	p.Path = dataroot.VersionDirIn(root, id, version)
	state := ledger.OwnLedgerPath(root)
	if err := plainDirs(filepath.Dir(state)); err != nil {
		return p, err
	}
	for _, path := range []string{state, state + ".lock"} {
		fi, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) && path != state {
			continue
		}
		if err != nil {
			return p, err
		}
		if !pathinfo.Plain(fi) || !fi.Mode().IsRegular() {
			return p, fmt.Errorf("账本或锁路径不是普通文件：%s", path)
		}
	}
	act := func(book *ledger.OwnLedger) error {
		recordedRoot, err := filepath.Abs(book.Root)
		if book.Root == "" || err != nil || !strings.EqualFold(recordedRoot, root) {
			return fmt.Errorf("账本数据根 %q 与卸载根 %q 不符", book.Root, root)
		}
		if _, err := os.Lstat(state + ".writing"); !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("不能确认临时账本路径为空，请核查 %s.writing", state)
		}
		parent := filepath.Dir(p.Path)
		if err := plainDirs(parent); err != nil {
			return err
		}
		items, err := os.ReadDir(parent)
		if err != nil {
			return err
		}
		for _, item := range items {
			if strings.HasPrefix(strings.ToLower(item.Name()), strings.ToLower(version+dataroot.RemovingInfix)) {
				return fmt.Errorf("此前卸载的残留：%s；请先核对账本，不自动删除", filepath.Join(parent, item.Name()))
			}
		}
		e := book.Entries[id]
		if e == nil || !slices.Contains(e.Versions, version) {
			return fmt.Errorf("账本没有登记 %s@%s", id, version)
		}
		for _, other := range e.Versions {
			if !safeVersion(other) {
				return fmt.Errorf("账本含不安全的版本路径：%q", other)
			}
			if other != version && strings.EqualFold(other, version) {
				return fmt.Errorf("版本目录名称冲突：%q 和 %q", version, other)
			}
		}
		if err := plainDirs(p.Path); err != nil {
			return err
		}
		if err := r.idleTree(p.Path, s); err != nil {
			return err
		}
		p.Active, p.Last = e.ActiveVersion == version, len(e.Versions) == 1
		if confirmation != "" && len(e.Versions) == 2 && s.Quirks.SharedProfile != "" {
			for _, v := range e.Versions {
				if v != version {
					dir, err := LocalVersionDir(root, book, id, v)
					if err != nil {
						return err
					}
					if err := prepareSharedProfile(root, book, s, dir); err != nil {
						return err
					}
				}
			}
		}
		if len(e.Versions) == 2 {
			for _, v := range e.Versions {
				if v != version {
					p.SoleRemaining = v
				}
			}
		}
		if confirmation == "" {
			return nil
		}
		dir, err := os.OpenRoot(parent)
		if err != nil {
			return err
		}
		// Close the directory handle before attempting to remove the empty home.
		residue := version + dataroot.RemovingInfix + strconv.FormatInt(time.Now().UnixNano(), 10)
		err = commitRemoval(dir, version, residue, func() error {
			// Recheck after isolation: a launch between the first probe and rename
			// must not turn a running installation into a partially deleted one.
			if err := r.idleTree(filepath.Join(parent, residue), s); err != nil {
				return err
			}
			link := ""
			if s.Quirks.SharedProfile != "" {
				base := filepath.Join(parent, residue)
				anchor, err := AnchorPath(base, s)
				if err != nil {
					return err
				}
				path := filepath.Join(base, filepath.Dir(anchor), s.Quirks.SharedProfile)
				kind, err := inspectSharedProfile(path, dataroot.FeatureDataDirIn(root, id))
				if err != nil {
					return err
				}
				if kind == profileLinked {
					if err := pathinfo.RemoveDir(path); err != nil {
						return err
					}
					link = path
				}
			}
			e.Versions = slices.DeleteFunc(e.Versions, func(v string) bool { return v == version })
			delete(e.Takeovers, version)
			if p.SoleRemaining != "" {
				e.ActiveVersion = p.SoleRemaining
			} else if p.Active {
				e.ActiveVersion = ""
			}
			if len(e.Versions) == 0 {
				delete(book.Entries, id)
			}
			err := book.Write(root)
			if err != nil && link != "" {
				return errors.Join(err, pathinfo.Junction(link, dataroot.FeatureDataDirIn(root, id)))
			}
			return err
		})
		dir.Close()
		if err != nil {
			return err
		}
		if p.Last {
			if err := os.Remove(parent); err != nil {
				return fmt.Errorf("已撤账并删除目标版本，软件目录仍有残留 %s：%w", parent, err)
			}
		}
		return nil
	}
	if confirmation == "" {
		book, err := ledger.ReadOwnLedger(root)
		if err != nil {
			return p, err
		}
		err = act(book)
		return p, err
	}
	err = ledger.WithOwnWrite(root, act)
	return p, err
}

func commitRemoval(dir *os.Root, version, residue string, write func() error) error {
	if err := dir.Rename(version, residue); err != nil {
		return fmt.Errorf("隔离版本目录失败：%w", err)
	}
	path := filepath.Join(dir.Name(), residue)
	if err := write(); err != nil {
		if _, check := dir.Lstat(version); !errors.Is(check, fs.ErrNotExist) {
			return errors.Join(err, fmt.Errorf("无法确认原路径空闲，不覆盖；隔离残留 %s", path))
		}
		if rollback := dir.Rename(residue, version); rollback != nil {
			return errors.Join(err, fmt.Errorf("回滚失败，隔离残留 %s：%w", path, rollback))
		}
		return fmt.Errorf("撤账前失败，已还原版本目录：%w", err)
	}
	if err := dir.RemoveAll(residue); err != nil {
		return fmt.Errorf("已撤账，但未删净隔离目录 %s：%w", path, err)
	}
	return nil
}

func (r removal) idleTree(target string, s spec.Spec) error {
	anchor, err := AnchorPath(target, s)
	if err != nil {
		return err
	}
	anchorPath := filepath.Join(target, anchor)
	sibling := ""
	if s.Quirks.SharedProfile != "" {
		sibling = filepath.Join(filepath.Dir(anchorPath), s.Quirks.SharedProfile)
	}
	exes := map[string][]string{}
	err = filepath.Walk(target, func(path string, fi fs.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if path == sibling {
			shared := dataroot.FeatureDataDirIn(r.root, s.ID)
			kind, err := inspectSharedProfile(path, shared)
			if err != nil {
				return err
			}
			if kind == profileLocal {
				return fmt.Errorf("版本内仍有资料 %s；请先退出软件，在归墟启动或接入以迁移，再卸载", path)
			}
			if fi.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !pathinfo.Plain(fi) {
			return fmt.Errorf("落位中有链接或重解析点：%s", path)
		}
		if s.Quirks.PreserveVersionData && path != target && !strings.EqualFold(path, anchorPath) {
			return fmt.Errorf("版本目录含随行文件 %s；请先退出软件，将随行数据完整备份到版本目录外并移走，再卸载", path)
		}
		if !fi.IsDir() && strings.EqualFold(filepath.Ext(fi.Name()), ".exe") {
			key := strings.ToLower(fi.Name())
			exes[key] = append(exes[key], path)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if s.Quirks.PortableProfileDir {
		if err := checkDBXLocalData(filepath.Dir(anchorPath)); err != nil {
			return err
		}
	}
	for name, files := range exes {
		procs, err := r.find(name)
		if err != nil {
			return fmt.Errorf("无法确认 %s 在场状态：%w", name, err)
		}
		for _, proc := range procs {
			if proc.DetailErr != nil || !filepath.IsAbs(proc.Path) {
				return fmt.Errorf("无法确认 %s PID %d 的身份：%v", name, proc.PID, proc.DetailErr)
			}
			fi, err := executableIdentity(proc.Path)
			if err != nil {
				return fmt.Errorf("无法核对 %s PID %d：%w", name, proc.PID, err)
			}
			for _, path := range files {
				candidate, err := executableIdentity(path)
				if err != nil {
					return fmt.Errorf("无法核对托管程序 %s：%w", path, err)
				}
				if os.SameFile(candidate, fi) {
					return fmt.Errorf("版本仍在运行：%s PID %d；请先退出", proc.Path, proc.PID)
				}
			}
		}
	}
	return nil
}

// Stat through an open handle: on Windows path-only FileInfo may defer the
// file-ID lookup to SameFile, where access errors silently become false.
func executableIdentity(path string) (fs.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Stat()
}

func uninstallSpecOK(s spec.Spec) error {
	if s.Layout.Anchor == "" {
		return fmt.Errorf("spec %q 缺落位锚点，卸位不知道卸哪个文件", s.ID)
	}
	return nil
}
