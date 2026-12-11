package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const wslReleaseSite = "https://github.com/microsoft/WSL/releases"
const wslReleaseFeed = "https://api.github.com/repos/microsoft/WSL/releases"

var wslMSIName = regexp.MustCompile(`(?i)^wsl\.[0-9]+(?:\.[0-9]+){2,3}\.(x64|arm64)\.msi$`)
var wslReleaseTag = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,79}$`)

type wslMSI struct {
	Name   string
	URL    string `json:"browser_download_url"`
	Size   int64
	Digest string
}

type wslRelease struct {
	Tag        string `json:"tag_name"`
	Prerelease bool
	Draft      bool
	Assets     []wslMSI
}

func (a wslMSI) architecture(tag string) string {
	m := wslMSIName.FindStringSubmatch(a.Name)
	if m == nil || !wslReleaseTag.MatchString(tag) || a.URL != wslReleaseSite+"/download/"+tag+"/"+a.Name || a.Size <= 0 || a.Size > 2<<30 {
		return ""
	}
	return strings.ToLower(m[1])
}

func (a wslMSI) checksum() string {
	s, ok := strings.CutPrefix(a.Digest, "sha256:")
	if !ok || len(s) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(s); err != nil {
		return ""
	}
	return strings.ToLower(s)
}

var wslHTTP = &http.Client{
	Timeout: 30 * time.Minute,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 8 || req.URL.Scheme != "https" || req.URL.User != nil || req.URL.Port() != "" {
			return errors.New("不安全的重定向")
		}
		switch req.URL.Hostname() {
		case "api.github.com", "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
			return nil
		}
		return errors.New("不是 GitHub 官方下载主机")
	},
}

func wslGet(ctx context.Context, client *http.Client, raw string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GitHub: %s", resp.Status)
	}
	return resp, nil
}

func wslFetchPage(ctx context.Context, page int) ([]wslRelease, bool, error) {
	if page < 1 {
		return nil, false, errors.New("页码无效")
	}
	resp, err := wslGet(ctx, wslHTTP, wslReleaseFeed+"?per_page=10&page="+strconv.Itoa(page))
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	var releases []wslRelease
	err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&releases)
	return releases, strings.Contains(resp.Header.Get("Link"), `rel="next"`), err
}

func wslSaveMSI(ctx context.Context, client *http.Client, tag string, a wslMSI, dir string, progress func(int64)) error {
	if a.architecture(tag) == "" || a.checksum() == "" || !filepath.IsAbs(dir) {
		return errors.New("无效的安装包、SHA-256 或目标目录")
	}
	resp, err := wslGet(ctx, client, a.URL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.ContentLength >= 0 && resp.ContentLength != a.Size {
		return errors.New("下载长度与官方记录不符")
	}
	f, err := os.CreateTemp(dir, ".wsl-*.part")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	w := io.MultiWriter(f, h)
	buf := make([]byte, 64<<10)
	var n int64
	var last time.Time
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		k, e := resp.Body.Read(buf)
		if k > 0 {
			n += int64(k)
			if n > a.Size {
				return errors.New("下载超过声明长度")
			}
			if _, err := w.Write(buf[:k]); err != nil {
				return err
			}
			if time.Since(last) >= 150*time.Millisecond || n == a.Size {
				progress(n)
				last = time.Now()
			}
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
	}
	if n != a.Size || hex.EncodeToString(h.Sum(nil)) != a.checksum() {
		return errors.New("大小或 SHA-256 校验失败")
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Publish the verified file atomically without replacing an existing installer.
	return os.Link(f.Name(), filepath.Join(dir, a.Name))
}

func wslTagPage(tag string) string { return wslReleaseSite + "/tag/" + url.PathEscape(tag) }
