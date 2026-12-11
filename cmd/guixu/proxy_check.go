package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

var proxySources = []string{"https://api.ipify.org", "https://ifconfig.me/ip", "https://icanhazip.com", "https://ip.3322.net", "https://ddns.oray.com/checkip"}
var orayAddress = regexp.MustCompile(`Current IP Address:\s*([0-9.]+)`)

type egressReading struct {
	source, value string
	ok            bool
	elapsed       time.Duration
}

func proxyReport(ctx context.Context, proxy *url.URL, skipTLS bool, sources []string) probeOutcome {
	target := proxy.Scheme + "://" + proxy.Host
	start := time.Now()
	tr := &http.Transport{Proxy: http.ProxyURL(proxy), TLSClientConfig: &tls.Config{InsecureSkipVerify: skipTLS}, DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	readings := make([]egressReading, len(sources))
	var wg sync.WaitGroup
	for i, source := range sources {
		wg.Add(1)
		go func() {
			defer wg.Done()
			begin := time.Now()
			r := &readings[i]
			defer func() { r.elapsed = time.Since(begin).Round(time.Millisecond) }()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
			if err != nil {
				r.value = "来源无效"
				return
			}
			r.source = req.URL.Host
			res, err := client.Do(req)
			if err != nil {
				r.value = "连接失败（请检查代理、认证及证书）"
				if ctx.Err() != nil {
					r.value = "已超时"
				}
				return
			}
			defer res.Body.Close()
			if res.StatusCode != 200 {
				r.value = fmt.Sprintf("HTTP %d", res.StatusCode)
				return
			}
			data, err := io.ReadAll(io.LimitReader(res.Body, 4097))
			if err != nil || len(data) > 4096 {
				r.value = "响应无效"
				return
			}
			raw := strings.TrimSpace(string(data))
			if req.URL.Host == "ddns.oray.com" {
				if m := orayAddress.FindStringSubmatch(raw); m != nil {
					raw = m[1]
				}
			}
			ip, err := netip.ParseAddr(raw)
			if err != nil || !ip.IsGlobalUnicast() || ip.IsPrivate() {
				r.value = "未返回公网 IP"
				return
			}
			r.value = ip.Unmap().String()
			r.ok = true
		}()
	}
	wg.Wait()
	counts := map[string]int{}
	valid := 0
	for _, r := range readings {
		if r.ok {
			counts[r.value]++
			valid++
		}
	}
	best := ""
	for _, r := range readings {
		if r.ok && counts[r.value] > counts[best] {
			best = r.value
		}
	}
	status := "失败：所有来源均未取得出口 IP"
	if best != "" {
		status = fmt.Sprintf("成功：出口 %s（%d/%d 个有效来源一致）", best, counts[best], valid)
	}
	if skipTLS {
		status += " · 未校验证书，结果不可信"
	}
	return probeOutcome{target: target, status: status, elapsed: time.Since(start).Round(time.Millisecond).String(), readings: readings}
}

func (o probeOutcome) copyText() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n%s\n耗时 %s", o.target, o.status, o.elapsed)
	for _, r := range o.readings {
		fmt.Fprintf(&b, "\n%s · %s · %s", r.source, r.value, r.elapsed)
	}
	return b.String()
}
