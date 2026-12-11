package artifact

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestTransferRetriesFromZeroAndUsesResponseLength(t *testing.T) {
	body := []byte("verified")
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.(http.Flusher).Flush() // chunked, no known denominator
		w.Write([]byte("bad"))
	}))
	defer origin.Close()
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write(body)
	}))
	defer mirror.Close()
	c := Client{Mirrors: []string{"", mirror.URL + "/"}}
	var attempts [][][2]int64
	_, err := c.FetchContext(context.Background(), Asset{URL: origin.URL}, sumOf(body), filepath.Join(t.TempDir(), "asset"), func(n, total int64) {
		if n == 0 {
			attempts = append(attempts, nil)
		}
		if len(attempts) == 0 {
			t.Fatal("missing attempt reset")
		}
		i := len(attempts) - 1
		attempts[i] = append(attempts[i], [2]int64{n, total})
	})
	if err != nil || len(attempts) != 2 {
		t.Fatalf("attempts %v: %v", attempts, err)
	}
	first, second := attempts[0], attempts[1]
	if last := first[len(first)-1]; last[0] != 3 || last[1] > 0 {
		t.Fatalf("chunked: %v", first)
	}
	if last := second[len(second)-1]; last != [2]int64{8, 8} {
		t.Fatalf("mirror: %v", second)
	}
}
