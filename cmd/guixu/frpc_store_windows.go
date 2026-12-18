package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"guixu/internal/artifact"
)

var frpcVersion = regexp.MustCompile(`^v(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)

// frpcAssetPattern 是上游 windows_amd64 归档的资产名匹配式（frp_0.72.0_windows_amd64.zip）。
const frpcAssetPattern = "frp_*_windows_amd64.zip"

// frpcMaxArchive 是压缩包体量的合理上限（实测十几 MiB；超限即清单异常）。
const frpcMaxArchive = 256 << 20

// frpcRemoteShown 是远程表列出的条数上限（上游取 60 条，屏面先列最近这些；更早的手输标签装）。
const frpcRemoteShown = 15

type frpcStore struct{ root string }

// frpcGet 只取官方清单（api.github.com）；镜像永远拿不到判卷标准。
type frpcGet func(context.Context, string) (io.ReadCloser, error)

// frpcFetch 是资产字节的取数面：装配层接 artifact.Client.FetchContext
// （直连 + 加速镜像回退 + 按官方摘要硬校验），测试直接喂字节。
type frpcFetch func(ctx context.Context, a artifact.Asset, wantHex, dst string, report func(done, total int64)) error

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
	// 数值降序：字典序会把 v0.10.0 排到 v0.9.0 前头（引擎远程表同一口径）。
	sort.SliceStable(out, func(i, j int) bool { return frpcVerAfter(out[i], out[j]) })
	return out, nil
}

// frpcVerNums 把已验形的标签拆成三段数值。
func frpcVerNums(tag string) [3]int {
	var n [3]int
	for i, part := range strings.Split(strings.TrimPrefix(tag, "v"), ".") {
		if i >= len(n) {
			break
		}
		n[i], _ = strconv.Atoi(part)
	}
	return n
}

// frpcVerAfter 报告 a 是否数值更新。
func frpcVerAfter(a, b string) bool {
	na, nb := frpcVerNums(a), frpcVerNums(b)
	if na[0] != nb[0] {
		return na[0] > nb[0]
	}
	if na[1] != nb[1] {
		return na[1] > nb[1]
	}
	return na[2] > nb[2]
}

// frpcRelease 是官方远程版本面的一条（已按本页闸筛过）。
type frpcRelease struct {
	tag, date string
	size      int64
	asset     artifact.Asset
	digest    string
}

// frpcUpstream 把上游发布清单收窄到本托管面：稳定版、v 前缀三段号、
// 带官方 SHA-256 的 windows_amd64 归档，缺一条都不入围（无校验不装）。
// 排序按数值版本降序；published 只取日期（不换算时区，托管表同口径）。
func frpcUpstream(releases []artifact.Release) []frpcRelease {
	var out []frpcRelease
	for _, r := range releases {
		if r.Draft || r.Prerelease || !frpcVersion.MatchString(r.TagName) {
			continue
		}
		a, err := artifact.PickFor(r.Assets, frpcAssetPattern, r.TagName)
		if err != nil {
			continue
		}
		digest, err := artifact.AssetDigest(a)
		if err != nil || a.Size <= 0 || a.Size > frpcMaxArchive || strings.TrimSpace(a.URL) == "" {
			continue
		}
		date := r.Published
		if len(date) >= 10 {
			date = date[:10]
		}
		out = append(out, frpcRelease{tag: r.TagName, date: date, size: a.Size, asset: a, digest: digest})
	}
	sort.SliceStable(out, func(i, j int) bool { return frpcVerAfter(out[i].tag, out[j].tag) })
	return out
}

// installAsset 下载并硬校验一个已入围的官方资产：字节经 fetch（直连 + 镜像回退，
// 摘要在取数内复核）→ 解出 frpc.exe → 整目录改名落位到 root/tag。
func (s frpcStore) installAsset(ctx context.Context, tag string, a artifact.Asset, digest string, fetch frpcFetch, report func(int64, int64)) error {
	if !frpcVersion.MatchString(tag) {
		return errors.New("请输入稳定版本标签，例如 v0.71.0")
	}
	name := "frp_" + tag[1:] + "_windows_amd64"
	if a.Name != name+".zip" || a.Size <= 0 || a.Size > frpcMaxArchive || strings.TrimSpace(a.URL) == "" {
		return errors.New("官方资产清单异常，拒绝安装")
	}
	dest := filepath.Join(s.root, tag)
	if fi, err := os.Stat(filepath.Join(dest, "frpc.exe")); err == nil {
		if !fi.Mode().IsRegular() || fi.Size() == 0 {
			return fmt.Errorf("%s 目录内的 frpc.exe 异常，请先删除该版本目录", tag)
		}
		return fmt.Errorf("%s 已在本地，无需重复下载", tag)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(s.root, 0700); err != nil {
		return err
	}
	// 残壳目录（上次中断没落出 frpc.exe）会挡住改名：先清残骸再重装修复。
	if err := os.RemoveAll(dest); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(s.root, ".install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	archive := filepath.Join(tmp, "package.zip")
	if err = fetch(ctx, a, digest, archive, report); err != nil {
		return err
	}
	if err = frpcExtract(archive, name, filepath.Join(tmp, "frpc.exe")); err != nil {
		return err
	}
	if err = os.Remove(archive); err != nil {
		return err
	}
	return os.Rename(tmp, dest)
}

// installTag 是手输标签档：不在远程清单里的历史标签，先向 tags API 核验
// 这条发布真实、稳定、带摘要，再走与列表同一道 installAsset 装修链。
func (s frpcStore) installTag(ctx context.Context, tag string, get frpcGet, fetch frpcFetch, report func(int64, int64)) error {
	if !frpcVersion.MatchString(tag) {
		return errors.New("请输入稳定版本标签，例如 v0.71.0")
	}
	meta, err := get(ctx, "https://api.github.com/repos/fatedier/frp/releases/tags/"+tag)
	if err != nil {
		return errors.New("无法获取官方版本记录")
	}
	defer meta.Close()
	var r artifact.Release
	if json.NewDecoder(io.LimitReader(meta, 4<<20)).Decode(&r) != nil || r.TagName != tag || r.Draft || r.Prerelease {
		return errors.New("没有对应的官方稳定版")
	}
	a, err := artifact.PickFor(r.Assets, frpcAssetPattern, tag)
	if err != nil {
		return fmt.Errorf("没有提供官方 SHA-256 的 frp_%s_windows_amd64.zip", tag[1:])
	}
	digest, err := artifact.AssetDigest(a)
	if err != nil {
		return fmt.Errorf("没有提供官方 SHA-256 的 frp_%s_windows_amd64.zip", tag[1:])
	}
	return s.installAsset(ctx, tag, a, digest, fetch, report)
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
