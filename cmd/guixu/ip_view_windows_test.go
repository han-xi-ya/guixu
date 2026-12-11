package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestIPSingleTargetArguments(t *testing.T) {
	for _, target := range []string{"", "-t", "/?", "a b", "a,b", "example.org & whoami", "1.2.3.4/24", "http://example.org", "a\nb", "-n.example", "fe80::1%zone with spaces"} {
		if _, _, err := ipDiagnosticArgs(false, target, 4); err == nil {
			t.Errorf("accepted %q", target)
		}
	}
	name, args, err := ipDiagnosticArgs(true, " fe80::1%12 ", 15)
	if err != nil || name != "tracert.exe" || !slices.Equal(args, []string{"-d", "-h", "15", "-w", "1000", "fe80::1%12"}) {
		t.Fatalf("unexpected trace: %s %v %v", name, args, err)
	}
	name, args, err = ipDiagnosticArgs(false, "example.org", 8)
	if err != nil || name != "ping.exe" || !slices.Equal(args, []string{"-n", "8", "-w", "1000", "example.org"}) {
		t.Fatalf("unexpected ping: %s %v %v", name, args, err)
	}
	if _, _, err := ipDiagnosticArgs(false, "localhost", 100000); err == nil {
		t.Fatal("unbounded count")
	}
}

type ipTestTransport func(*http.Request) (*http.Response, error)

func (f ipTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestIPPublicValidatesProvider(t *testing.T) {
	for _, tc := range []struct {
		body   string
		code   int
		v4, ok bool
	}{
		{"8.8.8.8\n", 200, true, true}, {"2606:4700:4700::1111", 200, false, true},
		{"8.8.8.8", 200, false, false}, {"2001:db8::1", 200, true, false}, {"<html>", 200, true, false},
		{"192.168.1.1", 200, true, false}, {"8.8.8.8", 503, true, false}, {"8.8.8.8" + strings.Repeat(" ", 130), 200, true, false},
		{"100.64.0.1", 200, true, false}, {"100.127.255.255", 200, true, false}, {"100.128.0.1", 200, true, true},
		{"192.0.2.1", 200, true, false}, {"198.19.0.1", 200, true, false}, {"2001:db8::1", 200, false, false}, {"3fff::1", 200, false, false},
	} {
		client := &http.Client{Transport: ipTestTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tc.code, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})}
		got, err := ipPublic(context.Background(), client, "https://test.invalid", tc.v4)
		if (err == nil) != tc.ok || tc.ok && got != strings.TrimSpace(tc.body) {
			t.Errorf("%q: %q, %v", tc.body, got, err)
		}
	}
}

func TestIPJobCancelAndRetry(t *testing.T) {
	var j ipJob[string]
	woke := make(chan struct{}, 1)
	wake := func() { woke <- struct{}{} }
	complete := func() {
		t.Helper()
		select {
		case <-woke:
			j.poll()
		case <-time.After(time.Second):
			t.Fatal("no completion")
		}
	}
	j.start(wake, time.Minute, func(ctx context.Context) (string, error) { <-ctx.Done(); return "", ctx.Err() })
	j.start(wake, time.Minute, func(context.Context) (string, error) { t.Error("overlapping diagnostic"); return "", nil })
	j.cancel()
	complete()
	if j.status != "已取消" || j.done != nil {
		t.Fatal(j.status)
	}
	j.start(wake, time.Minute, func(context.Context) (string, error) { return "unreachable", errors.New("exit 1") })
	complete()
	if !strings.HasPrefix(j.status, "失败") || j.value != "unreachable" {
		t.Fatal(j)
	}
	j.start(wake, time.Minute, func(context.Context) (string, error) { return "reply", nil })
	complete()
	if j.status != "已完成" || j.value != "reply" {
		t.Fatal(j)
	}
}

// TestIPJobRestartDiscardsStale 锁定动作后重探的口径：restart 让在途旧侦查作废，
// 旧结果哪怕稍后才回来也不得覆盖屏上（新）状态。
func TestIPJobRestartDiscardsStale(t *testing.T) {
	var j ipJob[string]
	woke := make(chan struct{}, 8)
	wake := func() { woke <- struct{}{} }
	release := make(chan struct{})
	j.start(wake, time.Minute, func(context.Context) (string, error) { <-release; return "旧值", nil })
	j.restart(wake, time.Minute, func(context.Context) (string, error) { return "新值", nil })
	deadline := time.Now().Add(2 * time.Second)
	for j.status != "已完成" {
		j.poll()
		if time.Now().After(deadline) {
			t.Fatal("重发的侦查一直没落定")
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(release) // 旧侦查此刻才回话。
	for range 10 {
		j.poll()
		time.Sleep(5 * time.Millisecond)
	}
	if j.value != "新值" || j.status != "已完成" {
		t.Fatalf("旧侦查结果覆盖了新状态：%+v", j)
	}
}
