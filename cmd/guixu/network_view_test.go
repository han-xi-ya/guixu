package main

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestNetworkSingleTCP(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := checkNetworkTCP(ctx, ln.Addr().String()); err != nil {
		t.Fatal(err)
	}
	if got, err := networkAddress("[::1]", "443"); err != nil || got != "[::1]:443" {
		t.Fatalf("IPv6: %q, %v", got, err)
	}
	for _, p := range []string{"0", "65536", "80,443", "80-85"} {
		if _, err := networkAddress("127.0.0.1", p); err == nil {
			t.Errorf("accepted port %q", p)
		}
	}
}

func TestProxyReportUsesConfiguredProxy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Host != "fixture.invalid" {
			t.Errorf("unexpected target: %s", r.URL.Host)
		}
		if r.Header.Get("Proxy-Authorization") == "" {
			t.Error("proxy credentials missing")
		}
		if r.URL.Path == "/down" {
			w.WriteHeader(503)
			return
		}
		w.Write([]byte("8.8.8.8"))
	}))
	defer server.Close()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("demo", "private-password")
	o := proxyReport(context.Background(), u, false, []string{"http://fixture.invalid/a", "http://fixture.invalid/b", "http://fixture.invalid/down"})
	if !strings.Contains(o.status, "8.8.8.8（2/2") || !strings.Contains(o.copyText(), "503") || strings.Contains(o.copyText(), "private-password") {
		t.Fatalf("unexpected report: %+v", o)
	}
}

func TestSOCKS5AuthenticatedEgress(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, e := l.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(2 * time.Second))
		read := func(n int) []byte {
			b := make([]byte, n)
			if _, e := io.ReadFull(c, b); e != nil {
				return nil
			}
			return b
		}
		h := read(2)
		if len(h) != 2 || h[0] != 5 {
			return
		}
		read(int(h[1]))
		c.Write([]byte{5, 2})
		h = read(2)
		if len(h) != 2 || h[0] != 1 || string(read(int(h[1]))) != "demo" {
			return
		}
		h = read(1)
		if len(h) != 1 || string(read(int(h[0]))) != "password" {
			return
		}
		c.Write([]byte{1, 0})
		h = read(5)
		if len(h) != 5 || h[3] != 3 || string(read(int(h[4]))) != "fixture.invalid" {
			return
		}
		read(2)
		c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 80})
		if _, e = http.ReadRequest(bufio.NewReader(c)); e == nil {
			io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 7\r\n\r\n8.8.8.8")
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	o := proxyReport(ctx, &url.URL{Scheme: "socks5", Host: l.Addr().String(), User: url.UserPassword("demo", "password")}, false, []string{"http://fixture.invalid/"})
	if !strings.Contains(o.status, "成功：出口 8.8.8.8") {
		t.Fatal(o)
	}
}

func TestNetworkProbeSwitchTabWhileRunning(t *testing.T) {
	for owner := range networkTabs {
		other := 1 - owner
		state := networkProbeState{active: networkIdle}
		state.results[other] = probeOutcome{target: "旧目标", status: "之前的结果"}
		state.start(owner, "本次目标")
		if !strings.Contains(state.button(other), networkTabs[owner]) {
			t.Fatalf("other tab does not identify the pending probe: %q", state.button(other))
		}
		state.finish(probeOutcome{target: "本次目标", status: "成功"})
		if state.results[owner].status != "成功" || state.results[other].status != "之前的结果" || state.active != networkIdle {
			t.Fatalf("completion after switching from tab %d: %+v", owner, state)
		}
	}
}
