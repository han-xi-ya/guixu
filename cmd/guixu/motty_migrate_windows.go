package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"guixu/internal/dataroot"
	"guixu/internal/platform/windows/pathinfo"
	"guixu/internal/spec"
)

// mottyJunctionName 是 motty 旧版 SharedProfile 在版本目录里的便携资料联接名(历史布局)。
const mottyJunctionName = "motty-data"

// migrateMottyProfile 把旧的 junction 布局(data\<id> + 版本内 motty-data 联接)迁回软件
// 默认 %APPDATA%\motty(C 盘)。先删掉各版本目录里指向 data\<id> 的 junction(否则 motty 仍
// 按便携模式走 E 盘),再把 data\<id> 内容搬到 %APPDATA%\motty。保守:目标已存在则不动、
// 绝不覆盖(交用户核对);源不存在直接返回。幂等,可每次启动都跑。
func migrateMottyProfile(root string) error {
	cfg, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dst := filepath.Join(cfg, spec.AppMotty)
	src := dataroot.FeatureDataDirIn(root, spec.AppMotty)

	// 1. 删除版本目录里的 motty-data junction(仅删联接,不碰目标)。
	if vers, err := os.ReadDir(dataroot.SoftwareDirIn(root, spec.AppMotty)); err == nil {
		for _, v := range vers {
			if !v.IsDir() || dataroot.IsResidue(v.Name()) {
				continue
			}
			link := filepath.Join(dataroot.VersionDirIn(root, spec.AppMotty, v.Name()), mottyJunctionName)
			if fi, err := os.Lstat(link); err == nil && !pathinfo.Plain(fi) {
				if err := pathinfo.RemoveDir(link); err != nil {
					return fmt.Errorf("移除 motty 旧联接失败：%w", err)
				}
			}
		}
	}

	// 2. 迁移数据:源有、目标无 → 搬;目标已有 → 不覆盖(保留现状)。
	fi, err := os.Lstat(src)
	if err != nil || !fi.IsDir() {
		return nil
	}
	if _, err := os.Lstat(dst); err == nil {
		return nil
	}
	if err := copyTree(src, dst); err != nil {
		return fmt.Errorf("搬迁 motty 资料失败：%w", err)
	}
	return os.RemoveAll(src)
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return copyFile(path, target, info.Mode().Perm())
	})
}

func copyFile(from, to string, perm os.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
