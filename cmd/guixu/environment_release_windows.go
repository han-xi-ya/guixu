package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type releaseSource struct {
	label, url string
}

var environmentReleases = map[string]releaseSource{
	"git":  {"Git for Windows · 最新正式版", "https://api.github.com/repos/git-for-windows/git/releases/latest"},
	"go":   {"Go · 最新稳定版", "https://go.dev/VERSION?m=text"},
	"node": {"Node.js · 最新正式版（非 LTS 专区）", "https://nodejs.org/dist/latest/SHASUMS256.txt"},
}

var gitReleaseTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+\.windows\.[0-9]+$`)
var goReleaseTag = regexp.MustCompile(`^go1\.[0-9]+(?:\.[0-9]+)?$`)
var nodeReleaseFile = regexp.MustCompile(`(?m)^[0-9a-f]{64}[ \t]+node-(v[0-9]+\.[0-9]+\.[0-9]+)-win-x64\.zip\r?$`)

type envReleaseResult struct {
	name, version string
	checked       time.Time
	err           error
}

func queryEnvironmentRelease(name string) (string, error) {
	return fetchEnvironmentRelease(name, http.DefaultClient)
}

func fetchEnvironmentRelease(name string, client *http.Client) (string, error) {
	source, ok := environmentReleases[name]
	if !ok {
		return "", fmt.Errorf("不支持查询 %s", name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source.url, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("无法连接官方来源：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("官方来源返回 HTTP %d", resp.StatusCode)
	}
	const limit = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return "", fmt.Errorf("读取官方响应失败：%w", err)
	}
	if len(body) > limit {
		return "", fmt.Errorf("官方响应超过 1 MiB")
	}
	switch name {
	case "git":
		var v struct {
			Tag string `json:"tag_name"`
		}
		if err := json.Unmarshal(body, &v); err != nil {
			return "", fmt.Errorf("无法解析发布信息：%w", err)
		}
		if gitReleaseTag.MatchString(v.Tag) {
			return v.Tag, nil
		}
	case "go":
		line, _, _ := strings.Cut(string(body), "\n")
		if v := strings.TrimSpace(line); goReleaseTag.MatchString(v) {
			return v, nil
		}
	case "node":
		if m := nodeReleaseFile.FindSubmatch(body); m != nil {
			return string(m[1]), nil
		}
	}
	return "", fmt.Errorf("官方响应中未找到有效的正式版本号")
}
