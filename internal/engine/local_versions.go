package engine

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"guixu/internal/artifact"
	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

// LocalVersionDir resolves a ledger version to its actual executable directory,
// including a single package wrapper. A remote release is not required.
func LocalVersionDir(root string, book *ledger.OwnLedger, id, version string) (string, error) {
	s, ok := spec.Get(id)
	if !ok || !safeVersion(version) {
		return "", fmt.Errorf("无效的软件或版本：%s@%s", id, version)
	}
	e := book.Entries[id]
	if e == nil || !slices.Contains(e.Versions, version) {
		return "", fmt.Errorf("未登记本地安装：%s@%s", id, version)
	}
	dir := dataroot.VersionDirIn(root, id, version)
	if err := plainDirs(filepath.Dir(dir)); err != nil {
		return "", err
	}
	rel, err := AnchorPath(dir, s)
	if err != nil {
		return "", err
	}
	return filepath.Dir(filepath.Join(dir, rel)), nil
}

// SelectLocalVersion only changes the launch preference, never a live process.
func SelectLocalVersion(root, id, version string) error {
	return ledger.WithOwnWrite(root, func(book *ledger.OwnLedger) error {
		dir, err := LocalVersionDir(root, book, id, version)
		if err != nil {
			return err
		}
		s, _ := spec.Get(id)
		if s.Quirks.PortableProfileDir {
			if err := checkDBXLocalData(dir); err != nil {
				return err
			}
			if old := book.Entries[id].ActiveVersion; old != "" && old != version {
				from, err := LocalVersionDir(root, book, id, old)
				if err != nil {
					return err
				}
				if err := checkDBXLocalData(from); err != nil {
					return err
				}
			}
		}
		if want := book.Entries[id].Takeovers[version].ExeSHA256; want != "" {
			got, err := artifact.HashFile(filepath.Join(dir, filepath.Base(s.Layout.Anchor)))
			if err != nil {
				return err
			}
			if !strings.EqualFold(want, got) {
				return fmt.Errorf("%s 的程序与安装凭据摘要不符，未更改启动版本", version)
			}
		}
		if s.Quirks.SharedProfile != "" {
			if err := prepareSharedProfile(root, book, s, dir); err != nil {
				return err
			}
		}
		if err := book.SetActive(id, version, "机主选择下次启动版本"); err != nil {
			return err
		}
		return book.Write(root)
	})
}
