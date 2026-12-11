package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

type nanaRelease struct {
	version, digest string
	size            int64
	order           uint64
}

func nanaVersion(s string) (uint64, bool) {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return 0, false
	}
	var result uint64
	for _, part := range parts {
		v, err := strconv.ParseUint(part, 10, 16)
		if err != nil || strconv.FormatUint(v, 10) != part {
			return 0, false
		}
		result = result<<16 | v
	}
	return result, true
}

func (r nanaRelease) url() string {
	return "https://github.com/M2Team/NanaZip/releases/download/" + r.version + "/NanaZip_" + r.version + ".msixbundle"
}

func nanaGet(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GitHub：%s", resp.Status)
	}
	return resp.Body, nil
}

func nanaList(ctx context.Context) ([]nanaRelease, error) {
	body, err := nanaGet(ctx, "https://api.github.com/repos/M2Team/NanaZip/releases?per_page=100")
	if err != nil {
		return nil, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, (8<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 8<<20 {
		return nil, fmt.Errorf("发布列表过大")
	}
	return nanaParse(data)
}

func nanaParse(data []byte) ([]nanaRelease, error) {
	var feed []struct {
		Tag               string `json:"tag_name"`
		Draft, Prerelease bool
		Assets            []struct {
			Name, Digest string
			Size         int64
		}
	}
	if err := json.Unmarshal(data, &feed); err != nil {
		return nil, err
	}
	var list []nanaRelease
	for _, release := range feed {
		order, ok := nanaVersion(release.Tag)
		if !ok || release.Draft || release.Prerelease {
			continue
		}
		for _, asset := range release.Assets {
			sum, ok := strings.CutPrefix(asset.Digest, "sha256:")
			if !ok || len(sum) != 64 || asset.Size <= 0 || asset.Size > 1<<30 || asset.Name != "NanaZip_"+release.Tag+".msixbundle" {
				continue
			}
			if _, err := hex.DecodeString(sum); err != nil {
				continue
			}
			list = append(list, nanaRelease{release.Tag, strings.ToLower(sum), asset.Size, order})
			break
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].order > list[j].order })
	if len(list) == 0 {
		return nil, fmt.Errorf("没有带官方 SHA-256 的稳定版")
	}
	return list, nil
}

func (r nanaRelease) copyVerified(dst io.Writer, src io.Reader) error {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(src, r.size+1))
	if err != nil {
		return err
	}
	if n != r.size {
		return fmt.Errorf("包大小与官方记录不符")
	}
	if hex.EncodeToString(h.Sum(nil)) != r.digest {
		return fmt.Errorf("SHA-256 与官方摘要不符")
	}
	return nil
}
