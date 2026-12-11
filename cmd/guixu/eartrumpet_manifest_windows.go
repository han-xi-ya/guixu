package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

func earManifestVersion(ctx context.Context, endpoint string) (string, error) {
	data, err := earManifestBytes(ctx, endpoint)
	if err != nil {
		return "", err
	}
	return parseEarVersion(data)
}

func earManifestBytes(ctx context.Context, endpoint string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("官方清单 HTTP %d", resp.StatusCode)
	}
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errors.New("官方清单超过 1 MiB")
	}
	return data, nil
}

func parseEarVersion(data []byte) (string, error) {
	var doc struct {
		XMLName xml.Name `xml:"AppInstaller"`
		Bundle  struct {
			Name      string `xml:"Name,attr"`
			Version   string `xml:"Version,attr"`
			Publisher string `xml:"Publisher,attr"`
			URI       string `xml:"Uri,attr"`
		} `xml:"MainBundle"`
	}
	if err := xml.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), &doc); err != nil {
		return "", err
	}
	b := doc.Bundle
	u, err := url.Parse(b.URI)
	if b.Name != "40459File-New-Project.EarTrumpet" || b.Publisher != "CN=File-New-Project, O=File-New-Project, L=Purcellville, S=Virginia, C=US" || err != nil || u.Scheme != "https" || u.Host != "install.eartrumpet.app" || u.User != nil {
		return "", errors.New("清单包名、发布者或下载主机不符")
	}
	if _, ok := nanaVersion(b.Version); !ok {
		return "", errors.New("清单中的包版本无效")
	}
	return b.Version, nil
}
func earComparison(local, remote string) string {
	a, ok := nanaVersion(local)
	b, valid := nanaVersion(remote)
	if !ok || !valid {
		return "无法比较本机直装版本"
	}
	switch {
	case a < b:
		return "可更新至 " + remote
	case a > b:
		return "本机版本高于官方直装版本"
	default:
		return "已是官方直装版本"
	}
}
