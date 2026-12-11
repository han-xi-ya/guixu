package artifact

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// SiteReleases reads the official site's stable release-files feed, never a mirror.
func (c *Client) SiteReleases(feed string) ([]Release, error) {
	u, err := url.Parse(feed)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("无效的官方 HTTPS 清单地址")
	}
	timeout := c.ListTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feed, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.ua())
	client := *c.httpClient(timeout)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, releaseConnectionError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, releaseStatusError(resp, "", false)
	}
	const limit = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > limit {
		return nil, fmt.Errorf("官方清单超过大小限制")
	}
	var payload struct {
		Code *int
		Data struct {
			Version string
			Build   int64 `json:"version_code"`
			Channel string
			Files   []struct {
				Name, URL, MD5, SHA256 string
				Size                   int64
			}
		}
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	data := payload.Data
	if payload.Code == nil || *payload.Code != 0 || data.Version == "" || data.Build <= 0 || data.Channel != "stable" || len(data.Files) == 0 {
		return nil, fmt.Errorf("官网没有返回有效的稳定版清单")
	}
	r := Release{TagName: data.Version + "." + strconv.FormatInt(data.Build, 10)}
	for _, f := range data.Files {
		a, err := url.Parse(f.URL)
		if err != nil || a.Scheme != "https" || !strings.EqualFold(a.Host, u.Host) || a.User != nil || f.Size <= 0 {
			return nil, fmt.Errorf("官网资产地址或大小无效：%q", f.Name)
		}
		digest := ""
		if f.SHA256 != "" {
			digest = "sha256:" + f.SHA256
		} else if f.MD5 != "" {
			digest = "md5:" + f.MD5
		}
		r.Assets = append(r.Assets, Asset{Name: f.Name, URL: f.URL, Size: f.Size, Digest: digest})
	}
	return []Release{r}, nil
}
