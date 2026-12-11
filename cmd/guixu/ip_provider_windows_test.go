package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestIPProviderFallback(t *testing.T) {
	n := 0
	client := &http.Client{Transport: ipTestTransport(func(r *http.Request) (*http.Response, error) {
		n++
		body := "::1"
		if n == 2 {
			body = "1.1.1.1"
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	v, err := ipLookup(context.Background(), client, true)
	if err != nil || n != 2 || v != "1.1.1.1" {
		t.Fatal(n, v, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ipLookup(ctx, client, true); err != context.Canceled || n != 2 {
		t.Fatal(n, err)
	}
}
func TestIPLiveIPv4(t *testing.T) {
	if os.Getenv("GUIXU_TEST_PUBLIC_IPV4") != "1" {
		t.Skip("explicit live lookup only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if _, err := ipLookup(ctx, publicIPClient(), true); err != nil {
		t.Fatal(err)
	}
}
