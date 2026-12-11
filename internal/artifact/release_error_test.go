package artifact

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReleaseProxyConnectFailure(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			t.Errorf("unexpected proxy method: %s", r.Method)
		}
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer proxy.Close()
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "localhost")
	c := Client{APIBaseURL: "https://official.invalid"}
	_, _, err := c.RefreshReleases("owner", "repo")
	if err == nil || !strings.Contains(err.Error(), "代理设置") || !strings.Contains(err.Error(), "407") {
		t.Fatalf("CONNECT rejection lost proxy recovery instructions: %v", err)
	}
}

func TestReleaseForbiddenDistinguishesRateLimit(t *testing.T) {
	for _, limited := range []bool{true, false} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if limited {
				w.Header().Set("X-Ratelimit-Remaining", "0")
			}
			w.WriteHeader(http.StatusForbidden)
		}))
		c := Client{APIBaseURL: server.URL}
		_, _, err := c.RefreshReleases("owner", "repo")
		server.Close()
		if err == nil || !strings.Contains(err.Error(), "403") || strings.Contains(err.Error(), "限流") != limited {
			t.Fatalf("forbidden (limited=%v): %v", limited, err)
		}
	}
}
