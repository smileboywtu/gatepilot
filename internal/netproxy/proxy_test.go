package netproxy

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestResolveProxy(t *testing.T) {
	if got := ResolveProxy("http://search:8080", "http://global:8080"); got != "http://search:8080" {
		t.Fatalf("expected specific proxy, got %q", got)
	}
	if got := ResolveProxy("   ", "http://global:8080"); got != "http://global:8080" {
		t.Fatalf("expected fallback proxy, got %q", got)
	}
	if got := ResolveProxy("", ""); got != "" {
		t.Fatalf("expected empty proxy, got %q", got)
	}
}

func TestMatchNoProxy(t *testing.T) {
	cases := []struct {
		host    string
		noProxy string
		want    bool
	}{
		{"127.0.0.1:8080", "127.0.0.1,localhost,.local", true},
		{"localhost:3000", "127.0.0.1,localhost,.local", true},
		{"LOCALHOST", "127.0.0.1,localhost", true},
		{"api.service.local:443", "127.0.0.1,localhost,.local", true},
		{"local", ".local", true},
		{"example.com", "127.0.0.1,localhost,.local", false},
		{"sub.example.com", "example.com", true},
		{"notexample.com", "example.com", false},
		{"10.20.30.40:80", "10.0.0.0/8", true},
		{"192.168.1.1", "10.0.0.0/8", false},
		{"anything.org", "*", true},
		{"127.0.0.1:8080", "127.0.0.1:8080", true},
		{"127.0.0.1:9090", "127.0.0.1:8080", false},
		{"127.0.0.1", "", false},
	}

	for _, tc := range cases {
		if got := MatchNoProxy(tc.host, tc.noProxy); got != tc.want {
			t.Errorf("MatchNoProxy(%q, %q) = %v, want %v", tc.host, tc.noProxy, got, tc.want)
		}
	}
}

func TestNewHTTPTransportHTTPProxyAndNoProxy(t *testing.T) {
	var proxyHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.Header().Set("X-Via-Proxy", "yes")
		_, _ = w.Write([]byte("proxied:" + r.URL.String()))
	}))
	defer proxySrv.Close()

	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("direct"))
	}))
	defer directSrv.Close()

	// 1. Target NOT in NO_PROXY should route through proxySrv
	tr, err := NewHTTPTransport(proxySrv.URL, "localhost,.local")
	if err != nil {
		t.Fatalf("NewHTTPTransport failed: %v", err)
	}
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	resp, err := client.Get("http://target.example.test/hello")
	if err != nil {
		t.Fatalf("proxied GET failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if proxyHits.Load() != 1 || resp.Header.Get("X-Via-Proxy") != "yes" || string(body) != "proxied:http://target.example.test/hello" {
		t.Fatalf("expected request routed through proxy, hits=%d body=%q", proxyHits.Load(), string(body))
	}

	// 2. Target IN NO_PROXY (127.0.0.1) should bypass proxy and hit directSrv
	tr2, err := NewHTTPTransport(proxySrv.URL, "127.0.0.1,localhost")
	if err != nil {
		t.Fatalf("NewHTTPTransport failed: %v", err)
	}
	client2 := &http.Client{Transport: tr2, Timeout: 5 * time.Second}
	resp2, err := client2.Get(directSrv.URL + "/ping")
	if err != nil {
		t.Fatalf("direct GET failed: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if string(body2) != "direct" || proxyHits.Load() != 1 {
		t.Fatalf("expected NO_PROXY bypass, body=%q proxyHits=%d", string(body2), proxyHits.Load())
	}

	// 3. Invalid scheme returns error
	if _, err := NewHTTPTransport("ftp://127.0.0.1:21", ""); err == nil {
		t.Fatalf("expected error for unsupported proxy scheme")
	}
}

func TestTestProxy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	defer func() { _ = ln.Close() }()

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()

	ctx := context.Background()
	if err := TestProxy(ctx, "http://"+ln.Addr().String()); err != nil {
		t.Fatalf("expected TestProxy to succeed for live listener: %v", err)
	}
	if err := TestProxy(ctx, "socks5://"+ln.Addr().String()); err != nil {
		t.Fatalf("expected TestProxy to succeed for socks5 scheme: %v", err)
	}
	if err := TestProxy(ctx, "ftp://"+ln.Addr().String()); err == nil {
		t.Fatalf("expected TestProxy to reject unsupported scheme")
	}
	if err := TestProxy(ctx, ""); err == nil {
		t.Fatalf("expected TestProxy to reject empty URL")
	}
}
