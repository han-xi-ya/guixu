package dataroot

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"guixu/internal/platform/windows/pathinfo"
)

// BeginStaging 在写锁内为目标版本准备同盘临时目录。调用者用具名返回值
// defer finish(&err)；成功表示临时目录已改名落位，失败则仍归本次操作清理。
func BeginStaging(dest string) (string, func(*error), error) {
	parent, err := filepath.Abs(filepath.Dir(dest))
	if err != nil {
		return "", nil, err
	}
	created, err := ensurePlacementDir(parent)
	if err != nil {
		return "", nil, fmt.Errorf("建软件目录失败：%w", err)
	}

	tmp, err := os.MkdirTemp(parent, filepath.Base(dest)+TmpInfix)
	finish := func(result *error) {
		if *result == nil {
			return
		}
		// 目录若被换成重解析点，宁可报告残留，也不能越界清理。
		if e := checkPlacementDirs(parent); e != nil {
			*result = errors.Join(*result, fmt.Errorf("无法安全清理临时落位：%w", e))
			return
		}
		if tmp != "" {
			if e := os.RemoveAll(tmp); e != nil {
				*result = errors.Join(*result, fmt.Errorf("清理临时落位 %s 失败：%w", tmp, e))
			}
		}
		if created {
			// 即使目录里出现别的版本，也不能递归删除软件目录。
			if e := os.Remove(parent); e != nil && !errors.Is(e, os.ErrNotExist) {
				*result = errors.Join(*result, fmt.Errorf("移除本次新建的软件目录失败：%w", e))
			}
		}
	}
	if err != nil {
		err = fmt.Errorf("准备临时落位失败：%w", err)
		finish(&err)
		return "", nil, err
	}
	return tmp, finish, nil
}

func checkPlacementDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || !pathinfo.Plain(info) {
		return fmt.Errorf("%s 不是普通目录（链接或重解析点），拒绝落位", path)
	}
	return nil
}

func checkPlacementDirs(path string) error {
	if p := filepath.Dir(path); p != path {
		if err := checkPlacementDirs(p); err != nil {
			return err
		}
	}
	return checkPlacementDir(path)
}

// 自顶向下逐级核验；MkdirAll 会跟随已存在的链接祖先。
func ensurePlacementDir(path string) (bool, error) {
	p := filepath.Dir(path)
	if p == path {
		return false, checkPlacementDir(path)
	}
	if _, err := ensurePlacementDir(p); err != nil {
		return false, err
	}
	if err := checkPlacementDir(path); !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		if errors.Is(err, os.ErrExist) {
			return false, checkPlacementDir(path)
		}
		return false, err
	}
	return true, nil
}
