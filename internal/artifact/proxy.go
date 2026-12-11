package artifact

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
)

// SystemProxy resolves explicit environment and Windows manual proxy settings.
func SystemProxy(r *http.Request) (*url.URL, error) { return resolveProxy(r, userProxy) }

var artifactTransport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = func(r *http.Request) (*url.URL, error) {
		u, err := SystemProxy(r)
		if err != nil {
			return nil, fmt.Errorf("%w：%v", errProxyConfig, err)
		}
		return u, nil
	}
	t.OnProxyConnectResponse = func(_ context.Context, _ *url.URL, _ *http.Request, resp *http.Response) error {
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("%w：代理隧道返回 HTTP %d", errProxyConfig, resp.StatusCode)
		}
		return nil
	}
	return t
}()

func proxyEnv(name string) string {
	if s := os.Getenv(name); s != "" {
		return s
	}
	return os.Getenv(strings.ToLower(name))
}

func resolveProxy(r *http.Request, system func() (string, string)) (*url.URL, error) {
	host := strings.ToLower(strings.TrimSuffix(r.URL.Hostname(), "."))
	ip := net.ParseIP(host)
	if host == "localhost" || ip.IsLoopback() {
		return nil, nil
	}
	scheme := r.URL.Scheme
	if scheme != "https" && scheme != "http" {
		return nil, nil
	}
	port := r.URL.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	for _, entry := range strings.Split(proxyEnv("NO_PROXY"), ",") {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if _, network, err := net.ParseCIDR(entry); err == nil && network.Contains(ip) {
			return nil, nil
		}
		if h, p, err := net.SplitHostPort(entry); err == nil {
			if p != port {
				continue
			}
			entry = h
		}
		entry = strings.Trim(entry, "[]")
		if ip != nil && ip.Equal(net.ParseIP(entry)) {
			return nil, nil
		}
		if strings.HasPrefix(entry, "*.") {
			entry = entry[1:]
		}
		if entry != "" && (entry == "*" || host == entry || strings.HasSuffix(host, "."+strings.TrimPrefix(entry, "."))) {
			return nil, nil
		}
	}
	if env := proxyEnv(strings.ToUpper(scheme) + "_PROXY"); env != "" {
		if scheme == "http" && os.Getenv("REQUEST_METHOD") != "" {
			return nil, fmt.Errorf("CGI 环境下不接受 HTTP_PROXY")
		}
		return proxyURL(env)
	}
	server, bypass := system()
	for _, rule := range strings.Split(strings.ToLower(bypass), ";") {
		rule = strings.TrimSpace(rule)
		if rule == "<local>" && ip == nil && !strings.Contains(host, ".") {
			return nil, nil
		}
		if ok, _ := path.Match(rule, host); ok {
			return nil, nil
		}
		if ok, _ := path.Match(rule, net.JoinHostPort(host, port)); ok {
			return nil, nil
		}
	}
	for _, entry := range strings.Split(server, ";") {
		entry = strings.TrimSpace(entry)
		if key, value, ok := strings.Cut(entry, "="); ok {
			if !strings.EqualFold(strings.TrimSpace(key), scheme) {
				continue
			}
			entry = strings.TrimSpace(value)
		}
		if entry == "" {
			continue
		}
		return proxyURL(entry)
	}
	return nil, nil
}

func proxyURL(value string) (*url.URL, error) {
	if !strings.Contains(value, "://") {
		value = "http://" + value
	}
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("无效的代理地址")
	}
	return u, nil
}
