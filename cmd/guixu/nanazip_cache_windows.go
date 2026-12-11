package main

import (
	"context"
	"errors"
	"fmt"
	"guixu/internal/platform/windows/pathinfo"
	"guixu/internal/spec"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func nanaCachePath(r nanaRelease) (string, error) {
	if _, ok := nanaVersion(r.version); !ok {
		return "", fmt.Errorf("无效的 NanaZip 版本")
	}
	dir, err := nanaCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "NanaZip_"+r.version+".msixbundle"), nil
}

func nanaCacheDir() (string, error) {
	root, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "guixu", spec.PkgNanaZip), nil
}

type nanaLocalBundle struct {
	version string
	order   uint64
}

func nanaLocalBundles() ([]nanaLocalBundle, error) {
	dir, err := nanaCacheDir()
	if err != nil {
		return nil, err
	}
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []nanaLocalBundle
	for _, f := range files {
		name := strings.ToLower(f.Name())
		v, ok := strings.CutPrefix(name, "nanazip_")
		if !ok {
			continue
		}
		v, ok = strings.CutSuffix(v, ".msixbundle")
		if !ok {
			continue
		}
		n, ok := nanaVersion(v)
		if !ok {
			continue
		}
		info, err := f.Info()
		if err != nil {
			return nil, err
		}
		if info.Mode().IsRegular() && pathinfo.Plain(info) {
			rows = append(rows, nanaLocalBundle{v, n})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].order > rows[j].order })
	return rows, nil
}

type nanaProgressWriter struct {
	ctx         context.Context
	dst         io.Writer
	done, total int64
	report      func(int64, int64)
}

func (w *nanaProgressWriter) Write(b []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := w.dst.Write(b)
	w.done += int64(n)
	w.report(w.done, w.total)
	return n, err
}

func nanaDownloadCache(ctx context.Context, r nanaRelease, report func(int64, int64)) (string, error) {
	path, err := nanaCachePath(r)
	if err != nil {
		return "", err
	}
	body, err := nanaGet(ctx, r.url())
	if err != nil {
		return "", err
	}
	defer body.Close()
	if err = nanaStore(ctx, path, r, body, report); err != nil {
		return "", err
	}
	return r.version + "：下载缓存完成。", nil
}

// Publish only complete bundles verified against the official release record.
func nanaStore(ctx context.Context, path string, r nanaRelease, src io.Reader, report func(int64, int64)) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	var dst io.Writer = f
	if report != nil {
		dst = &nanaProgressWriter{ctx: ctx, dst: f, total: r.size, report: report}
	}
	err = r.copyVerified(dst, src)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func nanaCachedCopy(path string, r nanaRelease, dst io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return r.copyVerified(dst, f)
}

func nanaCacheAction(ctx context.Context, r nanaRelease, action string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	path, err := nanaCachePath(r)
	if err != nil {
		return "", err
	}
	switch action {
	case "删除缓存":
		info, e := os.Lstat(path)
		if e != nil {
			err = e
		} else if !info.Mode().IsRegular() || !pathinfo.Plain(info) {
			err = errors.New("缓存不是普通安装包，未删除")
		} else {
			err = os.Remove(path)
		}
	case "复核缓存":
		err = nanaCachedCopy(path, r, io.Discard)
	default:
		return "", fmt.Errorf("未知缓存操作")
	}
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%s：未找到缓存", r.version)
	}
	if err != nil {
		return "", fmt.Errorf("%s %s：%w", r.version, action, err)
	}
	return r.version + "：" + action + "完成。", nil
}
