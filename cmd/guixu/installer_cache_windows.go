package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"guixu/internal/platform/windows/filepin"
	"guixu/internal/platform/windows/pathinfo"
	"guixu/internal/spec"
)

func installerCacheBase(root string, s spec.Spec) string {
	return filepath.Join(root, "cache", "installers", s.ID)
}

func cachedInstallerVersions(root string, s spec.Spec) (versions []string, err error) {
	base := installerCacheBase(root, s)
	err = filepin.WithDir(base, func() error {
		rows, e := os.ReadDir(base)
		if e != nil {
			return e
		}
		for _, row := range rows {
			if installerVersion.MatchString(row.Name()) && row.IsDir() {
				versions = append(versions, row.Name())
			}
		}
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return
}

func installerPackage(root string, s spec.Spec, version string) (string, error) {
	if !installerVersion.MatchString(version) {
		return "", errors.New("安装包版本无效")
	}
	return filepath.Join(installerCacheBase(root, s), version, strings.ReplaceAll(s.Asset.Pattern, "{version}", version)), nil
}

func deleteInstaller(root string, s spec.Spec, version string) error {
	path, err := installerPackage(root, s, version)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	return filepin.WithDir(filepath.Dir(dir), func() error {
		err := filepin.WithDir(dir, func() error {
			rows, err := os.ReadDir(dir)
			if err != nil || len(rows) == 0 {
				return err
			}
			if len(rows) != 1 || !strings.EqualFold(rows[0].Name(), filepath.Base(path)) {
				return errors.New("目录包含其他文件，拒绝删除")
			}
			info, err := os.Lstat(path)
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() || !pathinfo.Plain(info) {
				return errors.New("拒绝删除非普通安装包")
			}
			return os.Remove(path)
		})
		if err != nil {
			return err
		}
		return os.Remove(dir)
	})
}

func checkInstaller(ctx context.Context, root string, s spec.Spec, version string, releases []installerRelease, launch func(string) error) error {
	if launch != nil && s.ID != spec.PkgDouzy && s.ID != spec.PkgRecordly {
		return errors.New("不支持此安装向导")
	}
	path, err := installerPackage(root, s, version)
	if err != nil {
		return err
	}
	var match *installerRelease
	for i := range releases {
		if releases[i].version == version {
			if match != nil {
				return errors.New("官方版本不唯一")
			}
			match = &releases[i]
		}
	}
	if match == nil {
		return errors.New("未找到带官方 SHA-256 的匹配版本")
	}
	return filepin.WithDir(filepath.Dir(path), func() error {
		rows, err := os.ReadDir(filepath.Dir(path))
		if err != nil {
			return err
		}
		if len(rows) != 1 || !strings.EqualFold(rows[0].Name(), filepath.Base(path)) {
			return errors.New("安装包目录内容异常")
		}
		f, err := filepin.OpenRead(path)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || !pathinfo.Plain(info) || info.Size() != match.asset.Size {
			return errors.New("安装包类型或大小不符")
		}
		hash := sha256.New()
		if _, err = io.Copy(hash, f); err != nil {
			return err
		}
		if fmt.Sprintf("%x", hash.Sum(nil)) != match.digest {
			return errors.New("官方 SHA-256 不匹配")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if launch != nil {
			return launch(path)
		}
		return nil
	})
}

func startInstallerWizard(path string) (func() error, error) {
	cmd := exec.Command(path)
	cmd.Dir = filepath.Dir(path)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Wait, nil
}
