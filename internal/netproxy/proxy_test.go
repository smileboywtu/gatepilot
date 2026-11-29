package netproxy

import (
	"context"
	"crypto/tls"
	"encoding/pem"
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

func TestNewProbeHTTPTransportSelfSigned(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("self-signed-ok"))
	}))
	defer srv.Close()

	// Default strict transport should fail x509 verification against self-signed server.
	strictTr, err := NewHTTPTransport("", "")
	if err != nil {
		t.Fatalf("NewHTTPTransport failed: %v", err)
	}
	strictClient := &http.Client{Transport: strictTr, Timeout: 5 * time.Second}
	if _, err := strictClient.Get(srv.URL); err == nil {
		t.Fatalf("expected strict NewHTTPTransport to fail x509 on self-signed server")
	}

	// Probe transport with InsecureSkipVerify=true should succeed with 200.
	probeTr, err := NewProbeHTTPTransport("", "", TLSOptions{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("NewProbeHTTPTransport failed: %v", err)
	}
	probeClient := &http.Client{Transport: probeTr, Timeout: 5 * time.Second}
	resp, err := probeClient.Get(srv.URL)
	if err != nil {
		t.Fatalf("expected probe GET to succeed on self-signed server, got: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "self-signed-ok" {
		t.Fatalf("unexpected response: status=%d body=%q", resp.StatusCode, string(body))
	}
}

func TestNewProbeHTTPTransportLegacyTLS10(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("legacy-tls10-ok"))
	}))
	srv.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS10,
		MaxVersion:   tls.VersionTLS10,
		CipherSuites: allTLSCipherSuiteIDs(),
	}
	srv.StartTLS()
	defer srv.Close()

	// Default strict transport (and probe without AllowLegacyTLS) should fail against TLS 1.0 server.
	strictTr, err := NewHTTPTransport("", "")
	if err != nil {
		t.Fatalf("NewHTTPTransport failed: %v", err)
	}
	if _, err := (&http.Client{Transport: strictTr, Timeout: 5 * time.Second}).Get(srv.URL); err == nil {
		t.Fatalf("expected strict NewHTTPTransport to fail against TLS 1.0 server")
	}

	noLegacyTr, err := NewProbeHTTPTransport("", "", TLSOptions{InsecureSkipVerify: true, AllowLegacyTLS: false})
	if err != nil {
		t.Fatalf("NewProbeHTTPTransport failed: %v", err)
	}
	if _, err := (&http.Client{Transport: noLegacyTr, Timeout: 5 * time.Second}).Get(srv.URL); err == nil {
		t.Fatalf("expected probe without AllowLegacyTLS to fail against TLS 1.0 server")
	}

	// Probe transport with InsecureSkipVerify + AllowLegacyTLS should negotiate TLS 1.0 and return 200.
	probeTr, err := NewProbeHTTPTransport("", "", TLSOptions{
		InsecureSkipVerify: true,
		AllowLegacyTLS:     true,
	})
	if err != nil {
		t.Fatalf("NewProbeHTTPTransport failed: %v", err)
	}
	resp, err := (&http.Client{Transport: probeTr, Timeout: 5 * time.Second}).Get(srv.URL)
	if err != nil {
		t.Fatalf("expected legacy TLS 1.0 probe GET to succeed, got: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "legacy-tls10-ok" {
		t.Fatalf("unexpected response: status=%d body=%q", resp.StatusCode, string(body))
	}
	if resp.TLS == nil || resp.TLS.Version != tls.VersionTLS10 {
		t.Fatalf("expected negotiated TLS version TLS 1.0 (0x%x), got %+v", tls.VersionTLS10, resp.TLS)
	}
}

func TestNewProbeHTTPTransportCustomCAPEM(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("custom-ca-ok"))
	}))
	defer srv.Close()

	cert := srv.Certificate()
	caPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: cert.Raw,
	})

	// With InsecureSkipVerify=false and CustomCAPEM set, client should verify and trust the server cert.
	probeTr, err := NewProbeHTTPTransport("", "", TLSOptions{
		InsecureSkipVerify: false,
		AllowLegacyTLS:     false,
		CustomCAPEM:        string(caPEM),
	})
	if err != nil {
		t.Fatalf("NewProbeHTTPTransport with CustomCAPEM failed: %v", err)
	}
	resp, err := (&http.Client{Transport: probeTr, Timeout: 5 * time.Second}).Get(srv.URL)
	if err != nil {
		t.Fatalf("expected CustomCAPEM probe GET to succeed, got: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "custom-ca-ok" {
		t.Fatalf("unexpected response: status=%d body=%q", resp.StatusCode, string(body))
	}

	// Invalid PEM should return an error.
	if _, err := NewProbeHTTPTransport("", "", TLSOptions{CustomCAPEM: "not-a-valid-pem"}); err == nil {
		t.Fatalf("expected error for invalid CustomCAPEM")
	}
}
