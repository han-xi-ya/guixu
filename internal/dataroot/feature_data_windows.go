package dataroot

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"guixu/internal/platform/windows/pathinfo"
)

// MigrateFeatureData moves a legacy feature directory without merging or overwriting it.
func MigrateFeatureData(root, id string) error {
	from := filepath.Join(root, id)
	info, err := os.Lstat(from)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || !pathinfo.Plain(info) {
		return fmt.Errorf("旧位置不是普通目录：%s", from)
	}

	parent := DataDirIn(root)
	if err := os.Mkdir(parent, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err = os.Lstat(parent)
	if err != nil {
		return err
	}
	if !info.IsDir() || !pathinfo.Plain(info) {
		return fmt.Errorf("新位置的上级不是普通目录：%s", parent)
	}

	to := FeatureDataDirIn(root, id)
	if err := pathinfo.MoveNew(from, to); err != nil {
		if _, statErr := os.Lstat(to); statErr == nil {
			if _, statErr := os.Lstat(from); errors.Is(statErr, os.ErrNotExist) {
				return nil // 另一个新进程已搬完（GUI 与 Piik CLI 共用此入口）。
			}
			return fmt.Errorf("新旧目录同时存在，未覆盖：%s → %s", from, to)
		}
		return fmt.Errorf("搬移 %s 到 %s：%w", from, to, err)
	}
	return nil
}
