package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var frpcVersion = regexp.MustCompile(`^v(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)

type frpcStore struct{ root string }
type frpcGet func(context.Context, string) (io.ReadCloser, error)

func (s frpcStore) versions() ([]string, error) {
	entries, err := os.ReadDir(s.root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && frpcVersion.MatchString(e.Name()) {
			fi, err := os.Stat(filepath.Join(s.root, e.Name(), "frpc.exe"))
			if err == nil && fi.Mode().IsRegular() {
				out = append(out, e.Name())
			}
		}
	}
	return out, nil
}

func (s frpcStore) install(ctx context.Context, tag string, get frpcGet) error {
	if !frpcVersion.MatchString(tag) {
		return errors.New("请输入稳定版本标签，例如 v0.71.0")
	}
	name := "frp_" + tag[1:] + "_windows_amd64"
	meta, err := get(ctx, "https://api.github.com/repos/fatedier/frp/releases/tags/"+tag)
	if err != nil {
		return errors.New("无法获取官方版本记录")
	}
	defer meta.Close()
	var r struct {
		Tag               string `json:"tag_name"`
		Draft, Prerelease bool
		Assets            []struct {
			Name, Digest string
			Size         int64
		}
	}
	if json.NewDecoder(io.LimitReader(meta, 4<<20)).Decode(&r) != nil || r.Tag != tag || r.Draft || r.Prerelease {
		return errors.New("没有对应的官方稳定版")
	}
	for _, a := range r.Assets {
		if a.Name != name+".zip" {
			continue
		}
		digest, ok := strings.CutPrefix(a.Digest, "sha256:")
		hash, err := hex.DecodeString(digest)
		if !ok || err != nil || len(hash) != sha256.Size || a.Size <= 0 || a.Size > 256<<20 {
			break
		}
		if err = os.MkdirAll(s.root, 0700); err != nil {
			return err
		}
		tmp, err := os.MkdirTemp(s.root, ".install-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		src, err := get(ctx, "https://github.com/fatedier/frp/releases/download/"+tag+"/"+a.Name)
		if err != nil {
			return errors.New("下载官方压缩包失败")
		}
		defer src.Close()
		archive := filepath.Join(tmp, "package.zip")
		f, err := os.Create(archive)
		if err != nil {
			return err
		}
		err = (nanaRelease{size: a.Size, digest: strings.ToLower(digest)}).copyVerified(f, src)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if err = frpcExtract(archive, name, filepath.Join(tmp, "frpc.exe")); err != nil {
			return err
		}
		if err = os.Remove(archive); err != nil {
			return err
		}
		return os.Rename(tmp, filepath.Join(s.root, tag))
	}
	return fmt.Errorf("没有提供官方 SHA-256 的 %s.zip", name)
}

func frpcExtract(archive, name, dest string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	var entry *zip.File
	for _, f := range z.File {
		if f.Name == name+"/frpc.exe" {
			if entry != nil || !f.Mode().IsRegular() || f.UncompressedSize64 == 0 || f.UncompressedSize64 > 256<<20 {
				return errors.New("客户端归档异常")
			}
			entry = f
		}
	}
	if entry == nil {
		return errors.New("归档缺少 frpc.exe")
	}
	src, err := entry.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	closeErr := dst.Close()
	if err != nil {
		return err
	}
	return closeErr
}
