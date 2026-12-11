package main

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type envRoundTrip func(*http.Request) (*http.Response, error)

func (f envRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEnvironmentOfficialRelease(t *testing.T) {
	for _, tc := range []struct {
		name, body    string
		status        int
		want, problem string
	}{
		{"git", `{"tag_name":"v2.52.0.windows.2"}`, 200, "v2.52.0.windows.2", ""},
		{"go", "go1.26.2\ntime 2026-01-01\n", 200, "go1.26.2", ""},
		{"node", strings.Repeat("a", 64) + "  node-v25.4.0-win-x64.zip\n", 200, "v25.4.0", ""},
		{"git", "{", 200, "", "无法解析"},
		{"go", "<html>oops", 200, "", "未找到有效"},
		{"node", "", 503, "", "HTTP 503"},
		{"git", "", 0, "", "offline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: envRoundTrip(func(r *http.Request) (*http.Response, error) {
				if tc.status == 0 {
					return nil, errors.New("offline")
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			v, err := fetchEnvironmentRelease(tc.name, client)
			if v != tc.want || (err != nil) != (tc.problem != "") || err != nil && !strings.Contains(err.Error(), tc.problem) {
				t.Fatalf("version=%q err=%v", v, err)
			}
		})
	}
}
