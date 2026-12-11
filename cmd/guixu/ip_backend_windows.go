package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"guixu/internal/platform/windows/ipinfo"
)

type ipAdapter struct {
	name                     string
	addresses, gateways, dns []string
}

func ipAdapters() ([]ipAdapter, error) {
	var cards []ipAdapter
	err := ipinfo.VisitAdapters(func(name string, addresses, gateways, dns []string) {
		cards = append(cards, ipAdapter{name: name, addresses: addresses, gateways: gateways, dns: dns})
	})
	return cards, err
}

func ipLookup(ctx context.Context, client *http.Client, v4 bool) (string, error) {
	sources := []string{"https://api6.ipify.org", "https://v6.ident.me"}
	if v4 {
		sources = []string{"https://api.ipify.org", "https://ip.3322.net", "https://ipv4.icanhazip.com"}
	}
	var failures []error
	for _, endpoint := range sources {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		attempt, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		ip, err := ipPublic(attempt, client, endpoint, v4)
		cancel()
		if err == nil {
			return ip, nil
		}
		failures = append(failures, fmt.Errorf("%s：%w", strings.TrimPrefix(endpoint, "https://"), err))
	}
	return "", errors.Join(failures...)
}

// IsGlobalUnicast includes shared, documentation, benchmark and reserved ranges.
var nonPublicRanges = [...]netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:2::/48"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("3fff::/20"),
}

// Accept only a literal address of the requested family from a fixed provider.
func ipPublic(ctx context.Context, client *http.Client, endpoint string, v4 bool) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 129))
	if err != nil {
		return "", err
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(string(data)))
	if len(data) > 128 || err != nil || ip.Zone() != "" || ip.Is4() != v4 || ip.Is4In6() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return "", errors.New("服务未返回有效的公网 IP")
	}
	for _, prefix := range nonPublicRanges {
		if prefix.Contains(ip) {
			return "", errors.New("查询源返回了非公网地址")
		}
	}
	return ip.String(), nil
}

func ipDiagnostic(ctx context.Context, trace bool, target string, n int) (string, error) {
	raw, err := ipinfo.Diagnostic(ctx, trace, target, n)
	if raw == "" && err != nil && ctx.Err() == nil {
		return "", err
	}
	return ipinfo.DiagnosticReport(raw, trace, n, ctx.Err() != nil), err
}

func ipDiagnosticArgs(trace bool, target string, n int) (string, []string, error) {
	return ipinfo.DiagnosticArgs(trace, target, n)
}
