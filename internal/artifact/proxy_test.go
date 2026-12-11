package artifact

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func cleanProxyEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "REQUEST_METHOD"} {
		t.Setenv(key, "")
		t.Setenv(strings.ToLower(key), "")
	}
}

func TestProxyRouting(t *testing.T) {
	cleanProxyEnv(t)
	const split = "http=plain.proxy:80;https=secure.proxy:443"
	for _, tc := range []struct {
		target, server, bypass, env, noProxy, want string
	}{
		{"https://example.org", split, "", "", "", "http://secure.proxy:443"},
		{"http://example.org", split, "", "", "", "http://plain.proxy:80"},
		{"https://example.org", "http=plain.proxy:80", "", "", "", ""},
		{"https://example.org", "proxy:3128", "", "", "", "http://proxy:3128"},
		{"https://example.org", split, "*", "env.proxy:3128", "", "http://env.proxy:3128"},
		{"https://localhost", split, "", "env.proxy:3128", "", ""},
		{"http://127.1.2.3", split, "", "", "", ""},
		{"https://[::1]", split, "", "", "", ""},
		{"http://printer", split, "<local>", "", "", ""},
		{"https://ci.example.org", split, "<local>;*.EXAMPLE.ORG:443", "", "", ""},
		{"https://ci.example.org", split, "", "env.proxy:3128", ".example.org:443", ""},
		{"https://10.2.3.4", split, "", "", "10.0.0.0/8", ""},
		{"https://badexample.org", split, "", "", "example.org", "http://secure.proxy:443"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			t.Setenv("HTTPS_PROXY", tc.env)
			t.Setenv("NO_PROXY", tc.noProxy)
			req := httptest.NewRequest("GET", tc.target, nil)
			u, err := resolveProxy(req, func() (string, string) { return tc.server, tc.bypass })
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			if u != nil {
				got = u.String()
			}
			if got != tc.want {
				t.Fatalf("proxy = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOfficialReleasesTunnelToOrigin(t *testing.T) {
	cleanProxyEnv(t)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "api.github.com:443" {
			t.Errorf("unexpected proxy request: %s %s", r.Method, r.Host)
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxy.Close()
	t.Setenv("HTTPS_PROXY", proxy.URL)
	preview := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("official release lookup fell back to preview")
	}))
	defer preview.Close()
	client := &Client{PreviewBases: []string{preview.URL}}
	if _, _, err := client.Releases("owner", "repo"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected local proxy refusal, got %v", err)
	}
}
